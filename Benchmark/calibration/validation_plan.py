#!/usr/bin/env python3
"""The frozen pre-registration of Story 10.4's steadiness validation campaign.

Separate from records.json ON PURPOSE. The candidate thresholds in here are
FROZEN FOR VALIDATION, not REGISTERED: records.json keeps both of its
thresholds unresolved and carrying no value, so the gate stays UNDECIDABLE,
no baseline can be stamped valid and CAP-4's episode reset stays refused for
every runtime while this campaign runs. Writing a value into records.json
would resolve the gate and unblock exactly what the researcher blocked.

Everything the campaign will judge by is fixed HERE and committed BEFORE the
first validation run, so no criterion can be chosen after seeing a result.
Run `python3 validation_plan.py --write` to regenerate the artifact and its
document; run it bare to check the committed pair still matches.
"""

import argparse
import json
import os
import sys

import records

HERE = os.path.dirname(os.path.abspath(__file__))
ARTIFACT = os.path.join(HERE, "validation-plan.json")
DOCUMENT = os.path.join(HERE, "VALIDATION-PLAN.md")

# --- the frozen numbers ----------------------------------------------------

# A RESEARCHER-SELECTED ENGINEERING TOLERANCE. It is not derived and no
# derivation is claimed for it: DRAKE AD-25 requires the SLO threshold to come
# from the baseline's normal range but leaves the method that turns a baseline
# into a normal range an explicitly deferred decision, due "before the first
# benchmark run", whose own stated input is the measured baseline -- the very
# baseline this gate decides the validity of. Deriving the tolerance from it
# would be circular, and inventing a derivation would be worse than admitting
# there is none. Ratified provisionally on 2026-12-23 for this campaign only.
CANDIDATE_AMPLITUDE_TOLERANCE = 0.10

# Chosen so that a clean result supports a <= 10% exceedance claim: with zero
# exceedances in 29 runs the exact one-sided 95% Clopper-Pearson upper bound
# is 9.81%. n=2 supports nothing of the kind -- see the amendment register.
CLEAN_RUNS_PER_RUNTIME = 29
CONFIDENCE = 0.95

LADDER_MAGNITUDES = 3
REPEATS_PER_RUNG = 2
INTERVENTION_TYPES = 2
NEGATIVE_CONTROLS_PER_RUNTIME = 2

RUNTIMES = ("go", "java", "node", "python")


def exact_upper_bound(n, confidence=CONFIDENCE):
    """Exact one-sided Clopper-Pearson upper bound on the rate, given ZERO
    observed events in n trials. Closed form at zero events: 1 - alpha**(1/n).
    Stated rather than approximated by the rule of three, which is looser
    (3/29 = 10.3% against the exact 9.81%)."""
    if n <= 0:
        raise records.Refusal(
            "a_bound_was_asked_for_zero_trials",
            "an exceedance bound over %r trials is not defined" % n)
    return 1.0 - (1.0 - confidence) ** (1.0 / n)


def candidate_thresholds():
    """The two gates' candidate values, FROZEN for this campaign.

    The bands are COMPUTED from the eight corrected tuning runs by the already
    ratified fitting procedure -- never typed -- so they can be recomputed by
    a reader. The amplitude tolerance is NOT computed: it is a fixed researcher
    selection, and a gate run must verify it equals this frozen value rather
    than re-fitting it from tuning data, which is the fitting the researcher
    excluded.
    """
    with open(records.ARTIFACT) as fh:
        registered_records = json.load(fh)
    margin = (registered_records["steady_state_selection"]["gate"]
              ["band_fitting_procedure"]["margin"]["value"])
    discovered, excluded = records.discover_tuning_runs()
    bands = {}
    for runtime in RUNTIMES:
        runs = discovered.get(runtime) or []
        if len(runs) != records.TUNING_RUNS_PER_RUNTIME:
            raise records.Refusal(
                "a_runtime_has_no_frozen_candidate_band",
                "runtime %r has %d valid tuning run(s) and the procedure fits "
                "a band from %d, so no candidate can be frozen for it"
                % (runtime, len(runs), records.TUNING_RUNS_PER_RUNTIME))
        series = {r: records._comparable_series(r) for r in runs}
        fit = records.fit_band_across(series, margin)
        bands[runtime] = {
            "candidate_band": fit["band"],
            "fitted_from": sorted(runs),
            "observed_maxima": fit["observed_maxima"],
            "combined_max": fit["combined_max"],
            "spread_relative": fit["spread_relative"],
        }
    return {
        "status": "CANDIDATE, frozen for validation. NOT registered: "
                  "records.json carries no value for either threshold, so "
                  "the gate is UNDECIDABLE, no baseline is valid and CAP-4's "
                  "episode reset stays refused for every runtime",
        "maximum_relative_change": {
            "statistic": "the maximum |relative change| over the selected "
                         "window AND the transition into it -- 96 transitions "
                         "for a 96-sample window, which is exactly what the "
                         "gate enforces",
            "margin_applied": margin,
            "per_runtime": bands,
        },
        "window_range_ratio": {
            "statistic": "(max(window) - min(window)) / mean(window) over the "
                         "selected window",
            "candidate_tolerance": CANDIDATE_AMPLITUDE_TOLERANCE,
            "how_it_was_set":
                "SELECTED BY THE RESEARCHER as an engineering tolerance. No "
                "derivation is claimed and none is available: DRAKE AD-25's "
                "normal-range method is a deferred decision whose own input "
                "is the measured baseline, so deriving this from it would be "
                "circular",
            "how_a_gate_run_must_treat_it":
                "VERIFIED against this frozen plan, never fitted from tuning "
                "data. It is a fixed number, so there is nothing to recompute "
                "from runs; the protection against editing it is that this "
                "artifact's content hash is committed",
            "zero_mean_windows":
                "UNDECIDABLE and refused. p95 is non-negative, so a zero mean "
                "means an all-zero window -- a dead request path, not a "
                "steady state. Never 0 and never a pass",
        },
        "both_gates_are_mandatory":
            "a window must pass BOTH independently. Neither may move the "
            "selected window: selection is the rule's job, validity is the "
            "gates'. A failure is a refusal, not a re-selection",
        "excluded_from_freezing": [
            {"run_id": r, "why": w} for r, w in sorted(excluded)],
    }


def acceptance_rules():
    n = CLEAN_RUNS_PER_RUNTIME
    return {
        "clean_runs_per_runtime": n,
        "admissibility_comes_first":
            "every run must pass all of the pilot's acceptance checks before "
            "it is an observation at all. A run failing those is INVALID and "
            "re-run in position -- it is not a rejection of the thresholds",
        "accept":
            "zero JOINT-gate failures across all %d valid runs for that "
            "runtime. A joint failure is a run failing either gate" % n,
        "reject":
            "one or more joint-gate failures. The thresholds then return to "
            "design. They are NOT re-fitted: re-fitting on a failure is the "
            "retrofit verify_band_provenance exists to refuse",
        "early_termination":
            "pre-declared: on the first joint-gate failure for a runtime, "
            "that runtime's arm stops. Continuing would only add runs to a "
            "result already decided",
        "retrospective_widening": "PROHIBITED, and refused by the guard",
        "what_a_clean_result_licenses":
            "with zero exceedances in %d runs, the exact one-sided 95%% "
            "Clopper-Pearson upper bound on the exceedance rate is %.2f%%. "
            "That is the whole claim. It is NOT a validated margin and NOT a "
            "5%% bound" % (n, 100 * exact_upper_bound(n)),
        "per_runtime_never_pooled":
            "each runtime is accepted or rejected on its own evidence. One "
            "runtime's rejection does not block the others",
        "run_order":
            "runtime order is randomised or interleaved across sessions, so a "
            "session-specific condition cannot land on one runtime only",
        "environment_recorded_per_run":
            "node load, conntrack and TIME_WAIT counts, pod CPU against its "
            "limit, and the image digest -- the saturation evidence the "
            "ratification's third binding condition requires",
        "every_attempt_preserved":
            "no run is excluded after the fact because of its result. Invalid "
            "runs are re-run in position and kept",
    }


def instability_arm():
    per = (LADDER_MAGNITUDES * REPEATS_PER_RUNG * INTERVENTION_TYPES
           + NEGATIVE_CONTROLS_PER_RUNTIME)
    return {
        "why":
            "clean runs can only show the gates do not fire spuriously. "
            "Nothing in them shows the gates fire when they should, so a "
            "clean campaign alone cannot say whether the thresholds "
            "discriminate anything",
        "runs_per_runtime": per,
        "ladder":
            "%d magnitudes x %d repeats x %d intervention types, plus %d "
            "negative controls. A LADDER rather than repeats at one "
            "magnitude: the quantity of interest is the detection floor, and "
            "the ladder's monotone structure corroborates across rungs in a "
            "way repeats at a single magnitude cannot"
            % (LADDER_MAGNITUDES, REPEATS_PER_RUNG, INTERVENTION_TYPES,
               NEGATIVE_CONTROLS_PER_RUNTIME),
        "what_the_repeats_support":
            "all-detected at %d repeats bounds the miss rate at %.0f%% only, "
            "so two repeats per rung prove CAPABILITY, not reliability. A "
            "reliability claim would need ten per rung"
            % (REPEATS_PER_RUNG, 100 * exact_upper_bound(REPEATS_PER_RUNG)),
        "interventions": [
            {
                "id": "A",
                "what": "an offered-rate step inside the selected window, "
                        "200 -> 200+delta -> 200 req/s, through the existing "
                        "ladder mechanism",
                "verified_by":
                    "the generator's own achieved_rate series and the served "
                    "request counter. INDEPENDENT of p95, so the "
                    "verification does not read the statistic under test",
                "disturbs_no_pod": True,
            },
            {
                "id": "B",
                "what": "CPU competition on the measured pod's node, from a "
                        "co-scheduled competitor Deployment scaled up for the "
                        "declared window and back to zero after",
                "why_not_ad_5_cpu_stress":
                    "CB AD-5's cpu-stress was the first choice and cannot "
                    "drive a magnitude ladder: the Fault API carries `target` "
                    "and `fault_type` only, and faultinject.go states outright "
                    "that magnitudes are not that package's concern. "
                    "kubectl exec into the measured container was the second "
                    "choice and is not uniform across runtimes, because "
                    "cloudbench/catalog:dev carries no shell. A co-scheduled "
                    "competitor is removable precisely, needs nothing inside "
                    "the measured pod, and works identically for all four",
                "verified_by":
                    "the COMPETITOR's own observed CPU, captured mid-window. "
                    "INDEPENDENT of p95. Deliberately not the measured pod's "
                    "own CPU: under node pressure that may FALL rather than "
                    "rise, so a threshold on it would read throttling -- the "
                    "disturbance working -- as an ineffective intervention",
                "disturbs_no_pod": False,
            },
        ],
        "classification": [
            {"intervention_verified": True, "a_gate_fired": True,
             "verdict": "TRUE POSITIVE", "disposition": "evidence of detection"},
            {"intervention_verified": True, "a_gate_fired": False,
             "verdict": "MISSED DETECTION",
             "disposition": "defines and publishes the detection floor at "
                            "that magnitude"},
            {"intervention_verified": False, "a_gate_fired": True,
             "verdict": "CONFOUNDED",
             "disposition": "invalid -- a gate fired on something other than "
                            "the intervention. Re-run"},
            {"intervention_verified": False, "a_gate_fired": False,
             "verdict": "INEFFECTIVE INTERVENTION",
             "disposition": "invalid -- says nothing about the gates. Re-run"},
        ],
        "only_two_are_evidence":
            "TRUE POSITIVE and MISSED DETECTION. The other two are re-run in "
            "position and preserved, never excluded by result -- which is "
            "what distinguishes an intervention that did not take from a gate "
            "that did not detect",
        "discriminates_when":
            "every VERIFIED intervention at the largest magnitude fires at "
            "least one gate in all repeats, AND every negative control passes "
            "both gates",
        "fails_to_discriminate_when":
            "the largest verified magnitude does not fire. Reported as a "
            "finding CONDITIONAL on this protocol, this 4m duration, this "
            "40% window rule and this single-node kind cluster. The "
            "thresholds are not adjusted in response, in either direction, "
            "and no claim is made that a runtime has no steady state",
        "a_failed_negative_control":
            "invalidates that session's injected runs -- the session itself "
            "was disturbed -- and they are re-run",
    }


def declared_corpus_census():
    """How many runs DECLARE each corpus, read from their own conditions.

    Conditions only, deliberately: no run is judged here. Judging every run
    costs most of a minute and this function runs on every regeneration and
    on every bare gate invocation. The population is therefore `runs whose
    own record declares the marker`, which is a larger set than the
    admissible one and is the right set for a BAR -- a bar excludes a run
    whether or not it was a valid measurement.
    """
    out = {"_scheduled_phase_2a": 0}
    for run_id in records.all_run_ids():
        rec = records.read_run(run_id)
        if rec is None:
            continue
        corpus = records.run_corpus(rec)
        out[corpus] = out.get(corpus, 0) + 1
        # Also conditions-only: `campaign_runs` would be the obvious call and
        # it goes through the corpus index, which judges every run.
        if records.campaign_attempt(rec) is not None:
            out["_scheduled_phase_2a"] += 1
    return out


def marker_bars():
    """What each non-class marker bars a run from, with its count DERIVED.

    The markers themselves come from records.RUN_MARKERS -- see
    separation_of_run_classes for why this is a mapping over that tuple
    rather than a second list -- and the counts come from
    declared_corpus_census rather than from prose. Both were typed by hand
    until they were found duplicating `test_validation_plan.py`'s pinned
    LADDER_RETAINED.

    The usable-verdict tally is NOT restated here. It is
    `test_validation_plan.py`'s LADDER_COUNTED and `report_validation.py`'s
    `instability_counted`, and deriving it needs a verdict per run, which
    needs every run judged -- too expensive for a function the gate calls.
    A second hand-typed copy of it is exactly what this change removed.
    """
    census = declared_corpus_census()
    return {
        "instability-case":
            "the ladder's own runs. Barred from band fitting, from the "
            "validation statistics and from every published baseline alike. "
            "%d runs declare this marker and are excluded from every clean "
            "statistic by this bar -- every attempt, whether or not it was a "
            "valid measurement, which is the population a bar acts on. How "
            "many of them carry a USABLE verdict is reported by "
            "report_validation.py and is deliberately not restated here: it "
            "needs a verdict per run, and a second typed copy of a count is "
            "what this bar carried before"
            % census.get(records.CORPUS_INSTABILITY, 0),
        "regime-diagnostic":
            "Story 10.4b's Phase 2a attempts. Barred from band fitting, from "
            "the validation statistics and from every published baseline "
            "alike -- exactly as `instability-case` is, and for the same "
            "reason: a diagnostic run declares `validation-run` as its class "
            "so that A7's exclusivity check has something to accept, and a "
            "consumer filtering on that class alone would pull it into the "
            "clean corpus. %d runs declare this marker and are excluded from "
            "every clean statistic by this bar, of which %d are the "
            "campaign's scheduled attempts and the rest are off schedule. "
            "The bar existed only as a code constant until Story 10.4d: "
            "`records.run_corpus` honoured it while this registered plan "
            "recorded nothing about it, so a reader of the plan concluded "
            "that only instability cases were barred"
            % (census.get(records.CORPUS_DIAGNOSTIC, 0),
               census["_scheduled_phase_2a"]),
    }


def separation_of_run_classes():
    """The class and marker vocabularies, IMPORTED from records.

    The `classes` list was a second copy of `records.RUN_CLASSES` until Story
    10.4d, and it had already gone stale: `records` carried the fourth class
    and this plan still declared three, so the registered statement of what
    A7's exclusivity covers excluded the one class the story added. A tuple
    with two definitions has one definition and one lie.
    """
    # Indexed over records.RUN_MARKERS, so a marker added there with no bar
    # recorded here raises KeyError and every regeneration of this artifact
    # stops. That is the same fail-loud direction run_corpus's terminal map
    # takes, and it is the direction that matters: the defect Story 10.4d
    # fixed was a bar the implementation enforced and the registered plan
    # said nothing about, so a silent omission is exactly what must not be
    # representable.
    declared = marker_bars()
    bars = {m: declared[m] for m in records.RUN_MARKERS}
    return {
        "classes": list(records.RUN_CLASSES),
        "classes_read_from": "`records.RUN_CLASSES`, imported rather than "
                             "restated. Every consumer reads the same tuple",
        "rule": "MUTUALLY EXCLUSIVE. A run carrying more than one is refused "
                "by both verifiers",
        "calibration_run":
            "the fourth class, added by Story 10.4d. A calibration run finds "
            "the actuator setting that delivers a rung target; it routes to "
            "its own corpus and is barred from the detection corpus, the "
            "clean corpus, the band fit and every published baseline. No "
            "calibration run contributes to a response curve, a floor or an "
            "MME. NO SUCH RUN EXISTS: the class is declared and has no member "
            "on disk",
        "markers": bars,
        "markers_read_from": "`records.RUN_MARKERS`. A marker says what was "
                             "done TO a run; a class says what the run is "
                             "FOR, and a marker is tested BEFORE a class",
        "instability_cases": bars["instability-case"],
        "why_tool_enforced":
            "a run that fed both the fit and a baseline makes the band "
            "circular, and naming discipline is not a control",
    }


def post_observation_amendments():
    """Every design change made AFTER data was seen, with what was seen. The
    register exists so the campaign's pre-registration cannot be read as if
    the whole design predated the evidence -- part of it does not."""
    return [
        {"id": "A1",
         "observed": "java's selected windows range 39.52% and 48.56% of "
                     "their own mean while passing the maximum-transition "
                     "gate",
         "amendment": "window_range_ratio added as a mandatory second gate"},
        {"id": "A2",
         "observed": "java r1 drifts -12.78% net across its window at a "
                     "monotone fraction of 0.42",
         "amendment": "the claim that a monotone fraction near 0.5 rules out "
                      "drift is WITHDRAWN -- it was the analyst's error, and "
                      "that very row refutes it. Drift is reported as a "
                      "diagnostic and carries no claim"},
        {"id": "A3",
         "observed": "fitting the amplitude bound from the tuning runs and "
                     "applying the ratified x1.5 margin would admit a 72.84% "
                     "window range for java",
         "amendment": "the amplitude fitting procedure is NOT ratified and "
                      "x1.5 is NOT extended to this statistic"},
        {"id": "A4",
         "observed": "DRAKE AD-25 requires a baseline-derived threshold but "
                     "leaves the normal-range method an explicitly deferred "
                     "decision whose own input is the measured baseline",
         "amendment": "the amplitude tolerance is a RESEARCHER-SELECTED "
                      "engineering tolerance of %g. No derivation is claimed "
                      "for it" % CANDIDATE_AMPLITUDE_TOLERANCE},
        {"id": "A5",
         "observed": "under exchangeability the probability that the next "
                     "valid run exceeds the UNSCALED maximum of n=2 runs is "
                     "1/(n+1) = 33%. The exceedance rate of the x1.5 BAND is "
                     "not quantifiable without distributional assumptions, "
                     "which is precisely why the margin is a design decision",
         "amendment": "the clean arm is sized at %d runs per runtime and "
                      "reported with exact one-sided Clopper-Pearson bounds"
                      % CLEAN_RUNS_PER_RUNTIME},
        {"id": "A6",
         "observed": "the eight tuning runs contain no instance of the "
                     "instability the gates exist to catch, so they cannot "
                     "evidence a true positive",
         "amendment": "a controlled instability arm added, with independent "
                      "verification of each intervention"},
        {"id": "A7",
         "observed": "nothing prevented one run from serving as tuning "
                     "evidence and as a published baseline",
         "amendment": "the three run classes are made mutually exclusive and "
                      "tool-enforced"},
        {"id": "A9",
         "observed": "CB AD-5's cpu-stress carries no magnitude parameter, so "
                     "intervention B as first written could not deliver the "
                     "three-rung ladder the plan declares",
         "amendment": "intervention B is a co-scheduled CPU competitor "
                      "instead, witnessed by its own CPU rather than the "
                      "measured pod's. Corrected BEFORE the instability arm "
                      "ran. It moves this artifact's content hash and touches "
                      "NO threshold: the four candidate bands and the 10% "
                      "tolerance are byte-identical across the change, so "
                      "clean-arm runs tagged with the superseded hash "
                      "34b54a82af81 were judged against exactly these values"},
        {"id": "A8",
         "observed": "fit_band measured the selected window alone -- 95 "
                     "transitions where the gate reads 96 -- and java tuning "
                     "r2's maximum IS its entry transition",
         "amendment": "a DEFECT, fixed; recorded here because correcting it "
                      "moved java's candidate band 1.43x (0.282869 -> "
                      "0.404643), so it is part of the provenance of the "
                      "numbers frozen in this plan"},
        # A10-A16 are the 2026-12-24 sprint change proposal's register,
        # recorded here by Story 10.4d. EACH ONE'S STATE IS THE STATE OF THE
        # IMPLEMENTATION, verified against the code before it was written
        # down -- an amendment recorded as made when only its design exists
        # would make this register the thing it was built to prevent. Three
        # are implemented, four are explicitly pending and say what each
        # awaits.
        {"id": "A10",
         "state": "IMPLEMENTED IN PART",
         "observed": "DRAKE AD-25's independence requirement, written as "
                     "`independent of p95`, would have forbidden the only "
                     "witness that can tell an INEFFECTIVE INTERVENTION from "
                     "a MISSED DETECTION -- the effect witness reads p95, "
                     "which is the observable, and is independent of the two "
                     "gate statistics computed from it",
         "amendment": "the requirement is RE-SCOPED from `independent of p95` "
                      "to `independent of the statistic under test`. This is "
                      "a change to an approved requirement and is flagged as "
                      "such. IMPLEMENTED SCOPE: the intervention witnesses "
                      "satisfy the ORIGINAL, stricter reading -- intervention "
                      "A is verified from the served-rate series and B from "
                      "the competitor's own CPU, and neither reads p95 at all "
                      "(classify_instability). The effect witness is what "
                      "needs the re-scoping, and witness.py asserts the "
                      "narrower property it relies on: a source-text check "
                      "that nothing in the module reads a threshold file, a "
                      "gate verdict or warmjudge. PENDING: the re-scoped "
                      "wording is not carried in any architecture note, so "
                      "AD-25 still reads as the original requirement"},
        {"id": "A11",
         "state": "IMPLEMENTED",
         "observed": "rung magnitudes existed only as offered-req/s literals "
                     "in shell (run-instability-ladder.sh's A_MAGNITUDES "
                     "`20 40 80`), and offered req/s is not monotone in "
                     "delivered effect: A40-r1 delivered 2.384x what A20-r2 "
                     "did, so the ladder's rungs inverted in the quantity "
                     "reaching the detector",
         "amendment": "the magnitude axis moves from offered req/s to "
                      "DELIVERED EFFECT in MME units, and `calibration-run` "
                      "is added as a fourth run class. Both shipped in Story "
                      "10.4d: witness.magnitude_in_mme_units is the axis, "
                      "called from rungs.py, and records.RUN_CLASSES carries "
                      "the fourth class with its own corpus. THE SWEEP THAT "
                      "WOULD POPULATE THE AXIS IS NOT RUN, so no rung has a "
                      "measured delivered effect and no calibration run "
                      "exists"},
        {"id": "A12",
         "state": "PENDING -- declared, not established",
         "observed": "a non-monotone response makes `the smallest magnitude "
                     "that fires` ill-defined, and both runtimes' ladders are "
                     "non-monotone in delivered effect",
         "amendment": "the detection floor is DEFINED by monotone closure "
                      "over verified disturbances, and NOT ESTABLISHED "
                      "carries a verified lower bound only when a verified "
                      "disturbance exists. AWAITS: the definition is written "
                      "in the proposal and is implemented by no function in "
                      "this repository -- no floor is computed, no monotone "
                      "closure is coded, and rungs.py publishes `no detection "
                      "floor has a value` rather than a floor. It needs the "
                      "sweep (10.4d) and the ladder re-run (10.4e)"},
        {"id": "A13",
         "state": "PENDING -- contradicted by the shipped segment sizes",
         "observed": "non-overlap does not establish independence, and the "
                     "controls show residual autocorrelation past the "
                     "observation window (go lag-10 +0.10; python lag-10 "
                     "-0.09, lag-20 -0.12, lag-30 -0.30)",
         "amendment": "segment length is set by measured `n_eff >= 20` and "
                      "the injection by `W + segment`, replacing the fixed "
                      "25 s. AWAITS: not implemented, and the shipped code "
                      "CONTRADICTS it -- witness.PRE_SAMPLES is 100 and "
                      "witness.DURING_SAMPLES is 15, the historical "
                      "injections' sizes, where python's measured n_eff at "
                      "15 samples is 4.45 against the required 20. Nothing "
                      "computes n_eff, nothing publishes it beside an "
                      "estimate, and O2 is unresolved: the ~6 m recording "
                      "P2's 130 s injection needs collides with the 4 m "
                      "admissibility requirement that all 58 clean runs, all "
                      "32 counted instability runs and both frozen "
                      "thresholds were established under -- where 58 counts "
                      "the two COMPLETED clean arms (29 go + 29 python) and "
                      "is NOT the 60 that `superseded_registrations` counts, "
                      "which is all four runtimes including the two arms that "
                      "stopped at their first failure"},
        {"id": "A14",
         "state": "PENDING -- the bound exists, the separation does not",
         "observed": "three repeats firing three times bounds the firing "
                     "probability below at 36.8%, which is consistent with a "
                     "gate that fires barely more than a third of the time",
         "amendment": "capability and reliability are separated, with the "
                      "36.8%% bound published beside any three-repeat floor. "
                      "AWAITS: a floor to publish it beside. The arithmetic "
                      "is available (exact_upper_bound), and the plan already "
                      "states what two repeats support, but no floor exists "
                      "and the ladder still runs %d repeats per rung rather "
                      "than three, so neither the capability claim nor its "
                      "bound has been made for any rung" % REPEATS_PER_RUNG},
        {"id": "A15",
         "state": "PENDING -- held, by its own terms",
         "observed": "intervention B as first written could not drive a "
                     "magnitude ladder, and the co-scheduled competitor that "
                     "replaced it has no declared CPU limit and no PSI "
                     "witness",
         "amendment": "intervention B is reinstated with an explicit CPU "
                      "limit, a PSI witness and sub-saturation magnitudes, "
                      "HELD UNTIL ITS SWEEP PASSES. AWAITS: that sweep. The "
                      "amendment is self-blocking and the sweep is not run, "
                      "so B's reinstatement has not happened: the committed "
                      "intervention is still the A9 competitor, witnessed by "
                      "its own observed CPU and not by PSI"},
        {"id": "A16",
         "state": "IMPLEMENTED",
         "observed": "report_validation.py tested the CLASS before the "
                     "MARKER, so all 45 instability runs recorded after the "
                     "exclusivity fix were counted as clean validation runs: "
                     "go's clean arm read 37 passing instead of 29 and its "
                     "exact one-sided bound was reported as 7.78% rather "
                     "than 9.81%, while python's completed 29/29 arm was "
                     "reported REJECTED on the strength of an injected run",
         "amendment": "run-class classification is corrected: "
                      "`instability-case` is a MARKER, not a class, and every "
                      "corpus consumer must exclude it before counting a "
                      "clean run. Fixed in Story 10.4a by routing every "
                      "consumer through records.run_corpus, which tests the "
                      "marker first. Story 10.4d recorded the amendment and "
                      "registered the SECOND marker's bar: `regime-diagnostic` "
                      "bars 25 diagnostic-corpus runs from every clean "
                      "statistic and existed only as a code constant -- "
                      "records.json, RECORDS.md and this plan carried zero "
                      "occurrences of it, so a reader of the registered plan "
                      "concluded only instability cases were barred"},
    ]


def superseded_registrations():
    """Every content hash this plan has had, and what each one covered.

    A document citing a superseded hash must still resolve to a record of
    what that hash applied to, or the citation is silently orphaned: 141 runs
    on disk carry `plan-b080e05fda96` in their own conditions, and a reader
    who cannot resolve that token cannot tell which plan judged them.

    The run census under each hash is a PINNED HISTORICAL COUNT, not a live
    one: every future run carries the current hash, so the counts under a
    superseded one are fixed forever. `test_validation_plan.py` recomputes
    them from the committed runs.
    """
    return [
        {"content_sha256_prefix": "34b54a82af81",
         "superseded_by": "b080e05fda96",
         "what_changed": "A9 -- intervention B became a co-scheduled CPU "
                         "competitor, corrected BEFORE the instability arm "
                         "ran",
         "thresholds_changed": "NONE. The four candidate bands and the 10% "
                               "tolerance are byte-identical across the "
                               "change, so clean-arm runs tagged with it were "
                               "judged against exactly the values frozen now",
         "what_it_applied_to":
             "clean-arm runs recorded before the A9 correction. Their own "
             "conditions carry `plan-34b54a82af81`"},
        {"content_sha256_prefix": "b080e05fda96",
         "superseded_by": "this registration",
         "what_changed":
             "Story 10.4d -- `calibration-run` added as a fourth run class "
             "and imported here instead of restated, `regime-diagnostic`'s "
             "bar registered, amendments A10-A16 recorded with each one's "
             "implementation state, the calibration sweep declared as "
             "explicitly not run, and this register added",
         "thresholds_changed": "NONE. The four candidate bands and the 10% "
                               "tolerance are byte-identical across the "
                               "change, exactly as they were across A9, so "
                               "every run tagged with the superseded hash was "
                               "judged against the values frozen now",
         "what_it_applied_to":
             "141 runs, whose own conditions carry `plan-b080e05fda96`: 60 "
             "clean-arm runs, the 56 retained instability-ladder attempts, "
             "and the 25 diagnostic-corpus runs of Story 10.4b's Phase 2a "
             "campaign -- 24 scheduled attempts plus one off-schedule smoke "
             "test. Every figure 10.4b published and every figure the "
             "instability arm published was judged under this hash",
         "which_population_the_counts_are_over":
             "runs that DECLARE each corpus (records.run_corpus over their own "
             "conditions) AND carry this plan hash -- not the admissible set "
             "and not one arm. The 60 clean-arm runs are all four runtimes "
             "together: 29 go + 29 python + 1 node + 1 java, the last two "
             "being the arms that stopped at their first joint-gate failure. "
             "It is NOT the `all 58 clean runs` the amendment register and "
             "rungs.json quote for O2, which counts the two COMPLETED arms "
             "only (29 go + 29 python). Two different populations, stated "
             "here because the two numbers sit in the same artifact pair"},
    ]


def calibration_sweep():
    """The sweep AC-4 needs, declared as EXPLICITLY NOT RUN.

    Sized here so the campaign's total is honest about what is outstanding,
    and marked so a reader cannot mistake a sized arm for a completed one.
    The rung declarations the sweep would be graded by are registered
    separately, in `rungs.json`.
    """
    # A COUNT, with the same weakness as LADDER_MAGNITUDES below: it agrees
    # with any two runtimes at all. It cannot be derived here -- `rungs.py`
    # imports this module, so importing it back is a cycle -- so the names are
    # carried beside the count and `test_rungs.py`'s
    # `test_the_sweep_is_sized_for_the_runtimes_that_have_an_axis` holds both
    # to the runtimes `rungs.json` actually declares targets for. A runtime
    # gaining or losing an axis fails that case rather than silently leaving
    # this arm mis-sized.
    runtimes_with_an_axis = ["go", "python"]
    per = LADDER_MAGNITUDES * INTERVENTION_TYPES
    return {
        "status": "NOT RUN",
        "why_not":
            "deferred by user decision 2026-12-26 (ledger entry 142) until "
            "measurement trustworthiness is established, via Phase 2b or "
            "another justified investigation. No live run was taken for it",
        "what_it_would_do":
            "find, per runtime and per intervention type, the actuator "
            "setting that delivers each rung target on the MME axis, and "
            "publish the delivered-effect interval of each rung so adjacent "
            "rungs can be shown separated",
        "rungs_per_runtime_per_type": LADDER_MAGNITUDES,
        "the_rung_values_are_not_here":
            "LADDER_MAGNITUDES is a COUNT, and a count agrees with any three "
            "numbers at all. The nominal multiples themselves are declared in "
            "rungs.json, which checks its own list against this count on "
            "import so the two cannot disagree",
        "runs_per_runtime": per,
        "runtimes_with_a_magnitude_axis": list(runtimes_with_an_axis),
        "runtimes_with_a_magnitude_axis_count": len(runtimes_with_an_axis),
        "the_runtime_list_is_checked_against_rungs_json":
            "this module cannot import `rungs` (that is a cycle), so the "
            "names are carried here and `test_rungs.py` holds them to the "
            "runtimes `rungs.json` declares targets for. `java` and `node` "
            "have no magnitude axis at all -- S(R) needs two admissible clean "
            "runs inside one regime and neither has them -- so a sweep sized "
            "for four runtimes would be sized for two that cannot be swept",
        "runs": per * len(runtimes_with_an_axis),
        "declared_separately_in": "`rungs.json` -- the magnitude axis, the "
                                  "three "
                                  "rung targets, assignment by calibrated "
                                  "nominal target, the retry limit and the "
                                  "adjacent-overlap refusal",
        "its_runs_are_barred":
            "a calibration run declares `calibration-run` and routes to its "
            "own corpus. It contributes to no response curve, no floor and no "
            "MME, and it reaches neither the clean arm nor the band fit nor "
            "any published baseline",
        "ac_4_is_unmet":
            "a calibration sweep publishes rung-separation evidence per "
            "runtime and per intervention type, and the ladder is refused if "
            "rungs overlap (I4). The refusal ships and the evidence does not, "
            "so AC-4 is UNMET and Story 10.4d does not close on it",
    }


def campaign_size():
    clean = CLEAN_RUNS_PER_RUNTIME * len(RUNTIMES)
    inst = instability_arm()["runs_per_runtime"] * len(RUNTIMES)
    sweep = calibration_sweep()
    return {
        "clean_runs": clean,
        "instability_runs": inst,
        "total_runs": clean + inst,
        "minutes_per_run_measured": 7,
        "estimated_hours": round((clean + inst) * 7 / 60.0, 1),
        "sessions":
            "necessarily spread across sessions, which is what the "
            "randomised or interleaved runtime order requires anyway",
        "calibration_sweep": sweep,
        "the_total_excludes_the_sweep":
            "the %d clean + %d instability runs above are the campaign as "
            "frozen. The calibration sweep's %d further runs are NOT in that "
            "total and NOT run: counting an unrun arm into a total is how a "
            "sized plan reads as a completed one"
            % (clean, inst, sweep["runs"]),
    }


def build():
    return {
        "campaign": "Story 10.4 steadiness threshold validation",
        "fixed_before":
            "committed before the first validation run. Every threshold, "
            "acceptance rule, ladder magnitude and repeat count in here is "
            "fixed in advance, so no criterion can be chosen after seeing a "
            "result",
        "candidate_thresholds": candidate_thresholds(),
        "acceptance": acceptance_rules(),
        "instability_arm": instability_arm(),
        "run_class_separation": separation_of_run_classes(),
        "post_observation_amendments": post_observation_amendments(),
        "superseded_registrations": superseded_registrations(),
        "campaign_size": campaign_size(),
        "what_stays_blocked":
            "band registration, baseline measurement and CAP-4's episode "
            "reset, for every runtime, until this campaign accepts",
    }


def render(reg):
    out = []
    w = out.append
    w("# The steadiness validation campaign\n")
    w("*Generated by `validation_plan.py --write`. Do not edit: "
      "`check-calibration` regenerates it and compares.*\n")
    w("Content hash `%s`.\n" % reg["registration"]["content_sha256"])
    w("%s\n" % records.sentence(reg["fixed_before"]))
    w("**What stays blocked:** %s.\n" % reg["what_stays_blocked"])

    ct = reg["candidate_thresholds"]
    w("## Candidate thresholds\n")
    w("**Status:** %s.\n" % ct["status"])
    w("%s\n" % records.sentence(ct["both_gates_are_mandatory"]))
    w("### Maximum relative change\n")
    w("*Statistic:* %s.\n" % ct["maximum_relative_change"]["statistic"])
    # spread_relative is (hi - lo) / lo, a FRACTIONAL EXCESS, so 0.160 means
    # the higher maximum is 16% above the lower -- a ratio of 1.160. Rendered
    # as both, because "0.160x" would read as a ratio and say the opposite.
    w("| runtime | candidate band | combined max | run-to-run spread | "
      "fitted from |")
    w("|---|---|---|---|---|")
    for rt in RUNTIMES:
        b = ct["maximum_relative_change"]["per_runtime"][rt]
        w("| %s | %.6g | %.6g | +%.1f%% (%.3fx) | %s |"
          % (rt, b["candidate_band"], b["combined_max"],
             100 * b["spread_relative"], 1 + b["spread_relative"],
             ", ".join(b["fitted_from"])))
    w("")
    w("### Window range ratio\n")
    rr = ct["window_range_ratio"]
    w("*Statistic:* %s.\n" % rr["statistic"])
    w("*Candidate tolerance:* **%g**.\n" % rr["candidate_tolerance"])
    w("*How it was set:* %s.\n" % rr["how_it_was_set"])
    w("*How a gate run must treat it:* %s.\n"
      % rr["how_a_gate_run_must_treat_it"])
    w("*Zero-mean windows:* %s.\n" % rr["zero_mean_windows"])
    if ct["excluded_from_freezing"]:
        w("*Excluded from freezing:* %d declared tuning run(s) that are not "
          "valid measurements.\n" % len(ct["excluded_from_freezing"]))

    w("## Acceptance\n")
    for k, v in sorted(reg["acceptance"].items()):
        w("- **%s:** %s" % (k.replace("_", " "), v))
    w("")

    arm = reg["instability_arm"]
    w("## The controlled instability arm\n")
    w("%s.\n" % records.sentence(arm["why"]))
    w("*Ladder:* %s.\n" % arm["ladder"])
    w("*What the repeats support:* %s.\n" % arm["what_the_repeats_support"])
    w("| intervention | what | verified by |")
    w("|---|---|---|")
    for i in arm["interventions"]:
        w("| %s | %s | %s |" % (i["id"], i["what"], i["verified_by"]))
    w("")
    w("| intervention verified | a gate fired | verdict | disposition |")
    w("|---|---|---|---|")
    for c in arm["classification"]:
        w("| %s | %s | **%s** | %s |"
          % ("yes" if c["intervention_verified"] else "no",
             "yes" if c["a_gate_fired"] else "no",
             c["verdict"], c["disposition"]))
    w("")
    w("*Only two are evidence:* %s.\n" % arm["only_two_are_evidence"])
    w("*Discriminates when:* %s.\n" % arm["discriminates_when"])
    w("*Fails to discriminate when:* %s.\n"
      % arm["fails_to_discriminate_when"])

    w("## Run-class separation\n")
    sep = reg["run_class_separation"]
    w("*Classes:* %s. %s.\n" % (", ".join("`%s`" % c for c in sep["classes"]),
                               records.sentence(sep["rule"])))
    w("*Read from:* %s.\n" % sep["classes_read_from"])
    w("*`calibration-run`:* %s.\n" % records.sentence(sep["calibration_run"]))
    # The markers, every one of them. The `regime-diagnostic` bar existed
    # only as a code constant until Story 10.4d, so a reader of this plan
    # concluded that only instability cases were barred -- which is why the
    # table is over records.RUN_MARKERS rather than over one hand-picked row.
    w("*Markers, and what each bars a run from.* %s.\n"
      % sep["markers_read_from"])
    w("| marker | barred from |")
    w("|---|---|")
    for marker in sorted(sep["markers"]):
        w("| `%s` | %s |" % (marker, sep["markers"][marker]))
    w("")

    w("## Post-observation amendments\n")
    w("Every design change made AFTER data was seen, with what was seen. "
      "Part of this design does not predate the evidence, and this register "
      "says which part.\n")
    w("A11, A16 and A10's implemented scope are shipped; A12-A15 are "
      "**pending** and each says what it still awaits. A state column that "
      "said IMPLEMENTED for a design nobody had written would make this "
      "register the thing it exists to prevent, so every state below was "
      "checked against the code -- A13 is *contradicted* by the segment "
      "sizes `witness.py` ships.\n")
    w("| # | state | observed | amendment |")
    w("|---|---|---|---|")
    for a in reg["post_observation_amendments"]:
        w("| %s | %s | %s | %s |"
          % (a["id"], a.get("state", "pre-dates this register"),
             a["observed"], a["amendment"]))
    w("")

    w("## Superseded registrations\n")
    w("A document citing a superseded hash must still resolve to a record of "
      "what that hash covered, or the citation is silently orphaned.\n")
    w("| hash | superseded by | what changed | thresholds | what it applied "
      "to |")
    w("|---|---|---|---|---|")
    for s in reg["superseded_registrations"]:
        w("| `%s` | `%s` | %s | %s | %s |"
          % (s["content_sha256_prefix"], s["superseded_by"],
             s["what_changed"], s["thresholds_changed"],
             s["what_it_applied_to"]))
    w("")
    for s in reg["superseded_registrations"]:
        if s.get("which_population_the_counts_are_over"):
            w("*Which population `%s`'s counts are over:* %s.\n"
              % (s["content_sha256_prefix"],
                 records.sentence(s["which_population_the_counts_are_over"])))

    cs = reg["campaign_size"]
    w("## Size\n")
    w("%d clean + %d instability = **%d runs, about %.1f hours** at a "
      "measured %d minutes per run. %s.\n"
      % (cs["clean_runs"], cs["instability_runs"], cs["total_runs"],
         cs["estimated_hours"], cs["minutes_per_run_measured"],
         records.sentence(cs["sessions"])))
    sw = cs["calibration_sweep"]
    w("### The calibration sweep: **%s**\n" % sw["status"])
    w("*Why not:* %s.\n" % records.sentence(sw["why_not"]))
    w("*What it would do:* %s.\n" % records.sentence(sw["what_it_would_do"]))
    w("*Size, if it were run:* %d rung(s) x %d intervention type(s) x %d "
      "runtime(s) with a magnitude axis (%s) = **%d runs**, which are NOT in "
      "the total above. %s.\n"
      % (sw["rungs_per_runtime_per_type"], INTERVENTION_TYPES,
         sw["runtimes_with_a_magnitude_axis_count"],
         ", ".join("`%s`" % r for r in sw["runtimes_with_a_magnitude_axis"]),
         sw["runs"], records.sentence(cs["the_total_excludes_the_sweep"])))
    w("*Its runs are barred:* %s.\n" % records.sentence(sw["its_runs_are_barred"]))
    w("*Declared separately in:* %s.\n" % sw["declared_separately_in"])
    w("**AC-4 is UNMET.** %s.\n" % records.sentence(sw["ac_4_is_unmet"]))
    return "\n".join(out) + "\n"


# This artifact's OWN provenance sentences, passed to records.register rather
# than inherited from its defaults -- which described the reference load and
# the selection rule, an artifact this one is deliberately separate from.
WHY_ONE_HASH = (
    "every criterion this campaign will be judged by registers together. A "
    "threshold means nothing without the acceptance rule that says what a "
    "result licenses, and an acceptance rule means nothing without the "
    "threshold it is applied to, so no consumer can pair one version of the "
    "gates with another version of the rules. A run records the first twelve "
    "characters of this hash in its own conditions, which is how a reader "
    "learns which plan judged it")
FIXED_BEFORE = (
    "the first validation run. Every threshold, acceptance rule, ladder "
    "magnitude and repeat count in here was fixed in advance, which is the "
    "property that makes this a PRE-registration: a criterion chosen after a "
    "result is seen can be chosen to suit it. What did NOT predate the "
    "evidence is listed in `post_observation_amendments`, each with what was "
    "observed, and superseded hashes stay resolvable in "
    "`superseded_registrations`")


def registered_plan():
    """`build()` stamped with THIS artifact's provenance sentences."""
    return records.register(build(), WHY_ONE_HASH, FIXED_BEFORE)


def committed():
    with open(ARTIFACT) as fh:
        return json.load(fh)


def frozen_amplitude_tolerance():
    """The tolerance a gate run must USE, read from the committed plan rather
    than from a literal in the checker. A checker carrying its own copy could
    drift from the frozen plan silently, which is the whole thing this
    artifact exists to prevent."""
    reg = committed()
    tol = (reg["candidate_thresholds"]["window_range_ratio"]
           ["candidate_tolerance"])
    if tol is None:
        raise records.Refusal(
            "the_frozen_plan_carries_no_amplitude_tolerance",
            "the committed plan carries no tolerance, so no amplitude "
            "verdict can be reached from it")
    return tol


def frozen_band(runtime):
    reg = committed()
    per = (reg["candidate_thresholds"]["maximum_relative_change"]
           ["per_runtime"])
    if runtime not in per:
        raise records.Refusal(
            "the_frozen_plan_carries_no_band_for_a_runtime",
            "the committed plan carries no candidate band for runtime %r, so "
            "no verdict can be reached for it" % runtime)
    return per[runtime]["candidate_band"]


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--write", action="store_true",
                    help="regenerate validation-plan.json and "
                         "VALIDATION-PLAN.md")
    args = ap.parse_args(argv)

    if args.write:
        reg = registered_plan()
        with open(ARTIFACT, "w") as fh:
            fh.write(json.dumps(reg, indent=2, sort_keys=True,
                                ensure_ascii=False) + "\n")
        with open(DOCUMENT, "w") as fh:
            fh.write(render(reg))
        print("wrote validation-plan.json and VALIDATION-PLAN.md (%s)"
              % reg["registration"]["content_sha256"][:12])
        return 0

    reg = committed()
    rebuilt = registered_plan()
    if reg != rebuilt:
        print("validation-plan.json is not what the tool renders: regenerate "
              "it with --write", file=sys.stderr)
        return 1
    if records.content_hash(reg) != reg["registration"]["content_sha256"]:
        print("validation-plan.json's content hash does not recompute",
              file=sys.stderr)
        return 1
    with open(DOCUMENT) as fh:
        if fh.read() != render(reg):
            print("VALIDATION-PLAN.md is not what the tool renders: "
                  "regenerate it with --write", file=sys.stderr)
            return 1
    print("ok  validation plan: both gates CANDIDATE and unregistered, "
          "%d clean runs per runtime, %d instability runs, hash %s"
          % (CLEAN_RUNS_PER_RUNTIME,
             reg["campaign_size"]["instability_runs"],
             reg["registration"]["content_sha256"][:12]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
