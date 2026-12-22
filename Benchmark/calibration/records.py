#!/usr/bin/env python3
"""Declare the calibration records AD-29's measurement steps are taken under.

This tool DECLARES and VERIFIES. It measures nothing, and it writes no measured
figure: the reference load is configuration the researcher chose, and the
selection rule is a rule, not a reading. Two blocks register together under one
content hash, on the convention `profiles/criteria.py` established, because
neither means anything alone -- a reference load without the rule that says which
samples are measured at it, or a rule without the load it selects under.

Run with no arguments to check that `records.json` and `RECORDS.md` are current.
`--write` regenerates both. `--verify-baseline <thresholds.yaml>` checks one
threshold file's validity claim against the calibration records it names.

RECORDS.md is GENERATED. Regenerate it; never edit it, or `check-calibration`
fails.
"""

import argparse
import hashlib
import json
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ARTIFACT = os.path.join(HERE, "records.json")
DOCUMENT = os.path.join(HERE, "RECORDS.md")
RUNS = os.path.join(HERE, "runs")
REPO = os.path.dirname(HERE)


class Refusal(Exception):
    """Raised for every refusal this tool performs, so callers can tell a
    refusal from a crash. Each carries the key it refused under."""

    def __init__(self, key, detail):
        super().__init__("%s: %s" % (key, detail))
        self.key = key
        self.detail = detail


# Every refusal this tool can raise. Declared rather than discovered so
# test_records.py can hold each one to being raised by some case: a key
# no case raises is a refusal nobody has seen fire.
REFUSAL_KEYS = (
    "a_baseline_run_is_not_steady_over_its_selected_window",
    "a_boundary_is_not_a_whole_number_of_microseconds",
    "a_carried_band_names_no_tuning_run",
    "a_declared_binding_condition_is_missing",
    "a_fitted_runtime_carries_no_band",
    "a_fitted_runtime_carries_no_range_bound",
    "a_named_run_carries_no_record",
    "a_named_run_carries_no_sample_series",
    "a_named_run_declares_no_runtime",
    "a_named_run_does_not_resolve",
    "a_named_run_is_not_a_bootstrap_run",
    "a_named_run_is_not_steady_over_the_selected_window",
    "a_named_run_records_no_image_digest",
    "a_named_run_was_not_taken_at_the_ratified_reference_load",
    "a_named_run_was_taken_on_a_different_image",
    "a_named_run_was_taken_under_a_different_cpu_limit",
    "a_registered_band_does_not_recompute",
    "a_registered_range_bound_does_not_recompute",
    "a_resolved_band_names_no_tuning_runs",
    "a_resolved_band_rests_on_a_provisional_margin",
    "a_run_id_is_not_a_path",
    "a_runtime_does_not_have_its_two_baseline_runs",
    "a_runtime_does_not_have_its_two_tuning_runs",
    "a_valid_baseline_carries_no_evidence",
    "a_valid_baseline_carries_no_measured_under",
    "a_valid_baseline_carries_no_validity_block",
    "an_unresolved_band_carries_a_value",
    "an_unresolved_band_carries_per_runtime_values",
    "an_unresolved_band_names_tuning_runs",
    "no_band_is_registered_for_this_runtime",
    "no_baseline_can_be_derived_while_the_band_is_provisional",
    "no_tuning_run_declares_itself",
    "the_artifact_carries_no_registration_block",
    "the_artifact_was_edited_after_registration",
    "the_band_is_already_registered",
    "the_band_margin_is_below_one",
    "the_band_margin_is_provisional",
    "the_baseline_does_not_declare_p95_latency_ms_valid",
    "the_baseline_rate_is_not_the_ratified_reference_load",
    "the_boundaries_are_not_ascending",
    "the_evidence_is_incomplete",
    "the_evidence_names_a_barred_tuning_run",
    "the_evidence_names_no_runs",
    "the_exported_boundaries_cannot_be_read",
    "the_file_carries_no_warm_baseline",
    "the_measured_under_configuration_is_incomplete",
    "the_measured_under_configuration_is_not_the_ratified_one",
    "the_measured_under_rate_is_not_the_ratified_reference_load",
    "the_named_runs_are_not_all_one_runtime",
    "the_recorded_histogram_boundaries_are_not_the_exported_ones",
    "the_reference_load_hash_does_not_match_the_registered_record",
    "the_registration_block_carries_no_content_sha256",
    "the_run_carries_no_comparable_samples",
    "the_selection_rule_hash_does_not_match_the_registered_record",
    "the_stated_sample_count_does_not_recompute",
    "the_stated_sample_count_is_not_a_positive_count",
    "the_steadiness_band_is_provisional",
    "the_steadiness_gate_did_not_pass",
    "the_thresholds_file_was_not_fully_updated",
    "the_tuning_window_admits_no_transition",
    "the_tuning_window_has_no_defined_transition",
)


# ---------------------------------------------------------------------------
# Block 1 -- the reference load. Configuration, ratified by the researcher.
# ---------------------------------------------------------------------------

def reference_load():
    return {
        "value_per_pod_requests_per_second": 200,
        "what_it_is":
            "the absolute offered rate per pod that the latency baseline is "
            "measured at. AD-29 makes this configuration, chosen and recorded "
            "by the researcher, and explicitly NOT a fraction of capacity -- "
            "which this value satisfies by construction, having been chosen "
            "for CAP-8 before any capacity figure existed",
        "ratified_by": "researcher",
        "ratified_on": "2026-12-22",
        "ratification_is_recorded_not_made_here":
            "this record carries a decision that was already taken. A tool "
            "that proposed a reference load would be deciding configuration, "
            "which AD-29 assigns to the researcher",
        "condition_set": {
            "cpu_limit": "250m",
            "memory_limit": "256Mi",
            "pods": "single pod, no scale",
            "node": "single node with nothing else scheduled",
            "images": "pre-loaded into the cluster before the run",
            "liveness_probe": "runway widened to initialDelay 180s, "
                              "failureThreshold 6",
            "warm_up_ladder": "50 + 100 + 150 req/s ahead of the measurement "
                              "window",
        },
        "binding_conditions": [
            {
                "id": "aggregate_throughput_verified",
                "requirement":
                    "the offered rate per pod is shown to have been actually "
                    "offered and actually served -- achieved rate and served "
                    "share reported beside the baseline, never assumed from "
                    "the request",
                "why":
                    "a baseline computed from a window where the load was not "
                    "actually delivered describes the generator, not the "
                    "application",
            },
            {
                "id": "per_pod_distribution_verified",
                "requirement":
                    "wherever more than one pod is present, the per-pod split "
                    "is reported",
                "why":
                    "long-lived connections pin traffic unevenly -- this "
                    "project measured 555/408/239 req/s across three pods "
                    "after a 1 -> 3 scale-out -- and a per-pod baseline taken "
                    "while one pod carried twice its share is not a per-pod "
                    "baseline",
            },
            {
                "id": "harness_saturation_ruled_out",
                "requirement":
                    "the generator, the request path and the node are each "
                    "shown not to be the binding constraint in the "
                    "measurement window: achieved against offered, error "
                    "counts, and the saturation signals this project has "
                    "measured -- TIME_WAIT climbing toward the port range, "
                    "conntrack, host load",
                "why":
                    "folding a harness limit into the application's normal "
                    "range propagates silently into AD-25's threshold and "
                    "from there into every violation verdict the benchmark "
                    "ever reports. This is the one error here that is "
                    "invisible downstream",
            },
            {
                "id": "estimated_knee_stays_provisional",
                "requirement":
                    "the ~875 req/s per-pod knee is labelled an extrapolation "
                    "wherever it appears. No story may cite it as measured, "
                    "derive a band edge from it, or size a sweep's upper "
                    "bound on it without stating what it is",
                "why":
                    "it is servedRatePerCPU 3505.2 x 0.25 CPU -- an "
                    "extrapolation FROM a measurement taken at 200 req/s, not "
                    "a measurement of a knee. The capacity ladder settles it",
            },
        ],
        "knee_estimate_note":
            "the ~875 req/s per-pod figure that appears in the surrounding "
            "discussion is an ESTIMATE and is recorded here only to be "
            "labelled one. It is not a measured value and nothing in this "
            "artifact derives from it",
    }


# ---------------------------------------------------------------------------
# Block 2 -- the steady-state selection rule, and the gate on it.
# ---------------------------------------------------------------------------

SELECTION_FRACTION = 0.4

# A window admitting no transition cannot be measured for steadiness, and so
# cannot pass the gate. Two samples is the smallest window that admits one.
MIN_WINDOW_SAMPLES = 2

# Ratified 2026-12-22 before any tuning run existed, and AMENDED 2026-12-23
# from two runs to FOUR after the first eight were measured: node's and
# python's two runs differed by 2.03x and 2.04x in the fitted statistic, which
# EXCEEDS the 1.5 margin meant to absorb run-to-run variation. The margin was
# deliberately NOT widened in response -- a larger allowance would carry no
# more statistical support than the smaller one -- so the estimator was
# strengthened instead: the maximum is now taken across four realisations per
# runtime. The margin stays at 1.5 and stays a ratified engineering
# allowance, not an estimate.
TUNING_RUNS_PER_RUNTIME = 4
BAND_MARGIN = 1.5

def steady_state_selection():
    sel = _steady_state_selection()
    # The fitted bands are merged in from their own committed artifact rather
    # than built here, so regenerating records.json cannot wipe a band. The
    # merge is narrow on purpose: only the four fields --register-band writes.
    fit = load_band_fit()
    if fit:
        for k in ("resolved", "value", "fitted_from",
                  "fitted_values_per_runtime", "fit_detail"):
            if k in fit:
                sel["gate"]["band"][k] = fit[k]
        if fit.get("barred_run_ids") is not None:
            sel["tuning_run_bar"]["barred_run_ids"] = fit["barred_run_ids"]
    return sel


def _steady_state_selection():
    return {
        "rule": {
            "id": "last_fraction_of_comparable_samples",
            "fraction": SELECTION_FRACTION,
            "statement":
                "the baseline is computed from the last 40% of each run's "
                "comparable samples, per run, and the two runs that pool into "
                "one baseline each contribute their own last 40%",
            "comparable":
                "a sample is comparable when it carries both signals the warm "
                "criterion compares -- a positive served-rate-per-CPU and a "
                "non-negative p95. An idle pod is not a fast pod",
            "registered_as_is_because":
                "this is the convention the 2026-10-27 runs were selected "
                "under, stated in calibration/runs/README.md. Registering it "
                "unchanged keeps the re-measurement a LIKE-FOR-LIKE re-reading "
                "of one known condition at finer resolution, which is what "
                "makes the reassessment a real comparison rather than two "
                "unrelated numbers",
            "rounding":
                "the selected count is round(n * fraction), with a floor of "
                "one sample, where n is the run's comparable-sample count. "
                "Declared because it is otherwise underdetermined for any n "
                "that is not a multiple of 5: 7 samples select 3, not 2 and "
                "not 4, and Python's round() breaks ties to even, so 5 "
                "samples select 2 rather than 3. A consumer reimplementing "
                "this rule must reproduce those two cases",
            "counted_over":
                "the SELECTED WINDOW, never the run total. This is the figure "
                "a baseline's sampleCount is checked against: the two "
                "committed Go bootstrap runs carry 240 comparable samples "
                "each, 480 together, and the baselines they produced were "
                "pooled from 192 -- the last 40% of each. A verifier "
                "recomputing the run total would refuse a truthful baseline "
                "and accept a false one",
            "its_own_weakness":
                "40% is a fraction, not a detection of steadiness. Nothing in "
                "the rule measures whether the tail it selects was actually "
                "steady. That is what the gate below is for, and recording "
                "the weakness here is why the gate exists rather than a "
                "wider fraction",
        },
        "gate": {
            "id": "selected_window_is_steady",
            "what_it_checks":
                "the longest suffix of comparable samples over which the "
                "per-sample |relative change| of p95 stays within the band "
                "below, compared against the window the rule selected",
            "gates": "baseline validity",
            "never_selects":
                "THE GATE CANNOT MOVE THE WINDOW. The selected window is the "
                "last 40% of comparable samples, always, whatever this gate "
                "finds. A failing gate refuses the baseline's validity; it "
                "never shrinks, grows, re-centres or substitutes the window, "
                "and no partial window is published. Selection and validity "
                "are separate decisions and this is the line between them",
            "failure_is_a_refusal_not_a_correction":
                "when the selected window is not steady, the baseline is "
                "refused validity and the run is reported as needing "
                "re-running under better conditions. Nothing is salvaged by "
                "re-selecting",
            "evaluated_per_run":
                "each run independently -- never pooled across runtimes, and "
                "never pooled across the two runs that make one baseline. "
                "Both runs must pass. One runtime's steadiness never stands "
                "in for another's",
            "criterion_amendments": [
                {
                    "date": "2026-12-23",
                    "amendment":
                        "the band is fitted from FOUR independent tuning runs "
                        "per runtime rather than two. The margin is unchanged "
                        "at 1.5 and the statistic is unchanged",
                    "why":
                        "the first eight tuning runs showed a within-pair "
                        "ratio in the fitted statistic of 1.09x (go), 1.15x "
                        "(java), 2.03x (node) and 2.04x (python). For half "
                        "the matrix, two runs under IDENTICAL conditions "
                        "differed by more than the margin that exists to "
                        "absorb run-to-run variation -- so a band of "
                        "max(pair) x 1.5 had a real chance of being exceeded "
                        "by a third run from the same process, and node's and "
                        "python's baselines would have failed the gate for a "
                        "reason that is a property of the procedure rather "
                        "than of the runtime",
                    "why_not_a_larger_margin":
                        "widening the margin after seeing the maxima would "
                        "carry no more statistical support than 1.5 does, and "
                        "the researcher's instruction was explicitly not to "
                        "treat 1.5 as validated. The defect is a WEAK "
                        "ESTIMATOR -- a maximum over two draws -- and the fix "
                        "for a weak estimator is more evidence, not a larger "
                        "allowance. Four runs per runtime; the margin is left "
                        "exactly where it was ratified",
                    "why_not_a_separate_drift_bound":
                        "not applicable to this amendment; see the entry "
                        "below",
                    "ordered_before":
                        "any baseline run was taken and any band was "
                        "registered. The first eight tuning runs are RETAINED "
                        "and contribute to the fit alongside the eight added, "
                        "since nothing about them was invalid -- they were "
                        "simply too few",
                    "runs_retained":
                        "all sixteen tuning runs, the first eight included. "
                        "The amendment adds evidence rather than discarding "
                        "any",
                },
                {
                    "date": "2026-12-22",
                    "amendment":
                        "a second, independent bound on the selected window's "
                        "RANGE ((max - min) / min), fitted by the same "
                        "procedure and the same ratified margin as the step "
                        "bound. Both bounds must pass and neither substitutes "
                        "for the other",
                    "why":
                        "the original criterion bounds each per-sample "
                        "|relative change| and so cannot see how far the "
                        "window travels in total, whether it gets there by "
                        "drifting or by oscillating. Measured over all eight "
                        "tuning windows before any band was registered: "
                        "java's spanned 37% and 39%, node's 21% and 20%, "
                        "python's 6% and 10%, with no step above 24.2% -- "
                        "and a baseline takes the MEAN of such a window, so "
                        "a figure drawn from a window spanning 39% "
                        "represents a range rather than a level",
                    "correction_to_the_original_motivation":
                        "this amendment was first justified by GRADUAL DRIFT, "
                        "and the measurement does not support that reading. "
                        "Net drift is small in every window (at most +7.6%, "
                        "java r2) and the monotone fraction sits at 0.50..0.54 "
                        "throughout, which is symmetric noise and not a walk. "
                        "What the step bound actually misses here is "
                        "OSCILLATION AMPLITUDE. The range bound catches "
                        "either, so the amendment stands, but the stated "
                        "reason is corrected rather than left to look like "
                        "evidence of something the runs did not show",
                    "why_not_a_separate_drift_bound":
                        "a drift of X% implies a range of at least X%, so a "
                        "drift bound beside a range bound would gate the same "
                        "property twice -- and drift turned out not to be "
                        "what these runs do. Drift is reported as a "
                        "DIAGNOSTIC beside the verdict (net drift, "
                        "half-to-half shift, monotone fraction) so a future "
                        "run that DOES walk is visible, rather than gated "
                        "separately",
                    "ordered_before":
                        "any baseline run was taken and any band was "
                        "registered, at the researcher's instruction. An "
                        "inadequacy found after the baselines exist can only "
                        "be fixed by re-running them",
                    "runs_retained":
                        "every tuning run taken under the unamended "
                        "criterion is RETAINED, including any that the "
                        "amended criterion refuses. A run that fails a gate "
                        "is evidence about the gate and about the runtime, "
                        "and deleting it would hide both",
                },
            ],
            "outlier_sensitivity_of_the_maximum": {
                "concern":
                    "the band is fitted from a MAXIMUM, the most "
                    "outlier-sensitive statistic available, so one scrape "
                    "glitch or one GC pause in a tuning window would set a "
                    "runtime's band for every baseline afterwards",
                "measured_before_registering":
                    "reported per run as `max_over_second_max`, "
                    "`max_over_median`, `transitions_above_half_the_max` and "
                    "`band_if_top_transition_dropped`, so how far the maximum "
                    "sits above the rest of its distribution is visible "
                    "rather than assumed",
                "what_the_tuning_runs_showed":
                    "the maximum was NOT outlier-driven in either runtime "
                    "measured before this record was written: go's top "
                    "transition sat 1.004x its second (55 transitions above "
                    "half the maximum) and java's 1.15x its second (23 "
                    "above half), so dropping the top transition moves the "
                    "band by 0% and 13% respectively. The statistic is "
                    "empirically safer here than its worst case, which is a "
                    "finding about these runtimes at this load and NOT a "
                    "general property of a maximum",
            },
            "band_fitting_procedure": {
                "declared_before": "any tuning run exists, which is the "
                "property that makes the band IDENTIFIED rather than chosen. "
                "A procedure written after the series arrive can be picked to "
                "suit them, and a band picked to suit the baseline runs it "
                "will later judge is circular twice over",
                "statistic": "max_absolute_relative_change",
                "second_statistic": "max_window_range",
                "both_bounds_must_pass":
                    "the step bound and the range bound are independent and "
                    "a window must satisfy both. See criterion_amendments "
                    "above for why the step bound alone is insufficient",
                "why_the_maximum_and_not_a_percentile":
                    "the gate enforces a MAXIMUM -- every transition in the "
                    "selected window must be within band -- so the band must "
                    "be fitted from the same statistic it is enforced as. "
                    "Fitting on a p99 and enforcing a max is a statistic "
                    "mismatch: it would admit a band that the very run it was "
                    "fitted from violates",
                "measured_over":
                    "the tuning run's own SELECTED WINDOW, by the registered "
                    "rule above -- not the whole series. The band must "
                    "describe the part of a run a baseline is computed from",
                "tuning_runs_per_runtime": TUNING_RUNS_PER_RUNTIME,
                "why_two_runs":
                    "one run's maximum is a weak estimator of the "
                    "population maximum it stands for, and two independent "
                    "runs make it a less weak one. The spread between each "
                    "runtime's two runs is reported beside its band so a "
                    "reader can see how far apart two realisations fell. "
                    "That spread is NOT a statistical validation of the "
                    "margin and must not be cited as one: n=2 per runtime "
                    "supports no confidence statement, and two runs agreeing "
                    "closely is consistent both with a stable process and "
                    "with a pair of correlated draws from a variable one. "
                    "The margin of %s is a RATIFIED ENGINEERING ALLOWANCE -- "
                    "chosen by the researcher before any run existed and "
                    "defensible as a decision, not as an estimate. Anything "
                    "stronger needs a sample size this procedure does not "
                    "take" % BAND_MARGIN,
                "combined_across_runs":
                    "the MAXIMUM across both runs, not the mean of their "
                    "maxima. The gate enforces a maximum, so combining by "
                    "mean would admit a band that one of the two runs it was "
                    "fitted from violates",
                "margin": {
                    "resolved": True,
                    "value": BAND_MARGIN,
                    "ratified": "2026-12-22, by the researcher, BEFORE any "
                    "tuning run existed -- which is the property that makes "
                    "the band identified rather than chosen. A margin "
                    "ratified after the maxima were known could have been "
                    "picked to clear them",
                    "why_a_margin_is_needed":
                        "a single tuning run's maximum UNDERESTIMATES the "
                        "population maximum it stands for. With no margin, "
                        "roughly half of otherwise sound baseline runs would "
                        "exceed the band by chance alone -- and a gate that "
                        "fails good runs at that rate is precisely the "
                        "pressure that produces a retrofitted band later. The "
                        "margin exists to absorb run-to-run variation, not to "
                        "make any particular run pass",
                    "why_it_is_a_researcher_decision":
                        "like the reference load itself. AD-29 makes the "
                        "reference load the researcher's decision and this is "
                        "the same class: a number that cannot be derived from "
                        "the data it will govern without becoming circular. "
                        "It was ratified, not defaulted, and the tool refuses "
                        "to fit a band from a margin that carries no value",
                },
                "per_runtime_not_shared": {
                    "default": "per runtime -- four bands, one each",
                    "why":
                        "the four runtimes are four different programs with "
                        "four different sources of latency variation (JIT "
                        "warm-up, garbage collection, interpreter overhead, "
                        "goroutine scheduling), and Story 10.4 verifies each "
                        "runtime independently with no figure copied from or "
                        "inferred from another. A single shared band pools "
                        "four variability profiles into one number and would "
                        "let the most variable runtime set a bound the "
                        "steadiest is then judged by -- or the reverse",
                    "a_shared_band_requires_justification":
                        "it is not forbidden, but it must be EARNED by "
                        "measurement and the measurement must be reported. "
                        "The comparison is made after the four tuning runs "
                        "exist and never before: whether one band is "
                        "defensible is a property of the four measured "
                        "distributions, not something decidable now",
                    "what_would_justify_one":
                        "the four fitted maxima agreeing closely enough that "
                        "one band is not materially looser than any runtime's "
                        "own -- a comparison this record reports rather than "
                        "assumes. Pooling would otherwise hide exactly the "
                        "per-runtime difference the four separate baselines "
                        "exist to expose",
                },
            },
            "band": {
                "resolved": False,
                "value": None,
                "fitted_from": [],
                "fitted_values_per_runtime": {},
                "must_recompute_from_its_tuning_runs":
                    "a registered band is RECOMPUTED from the runs named in "
                    "`fitted_from` and refused when it does not match, the "
                    "same way a baseline's sample count is recomputed rather "
                    "than trusted. This is the anti-retrofit guard and it is "
                    "mechanical: a band cannot be widened to make a failing "
                    "baseline run pass without either changing the tuning "
                    "runs it names -- which is visible in the record and in "
                    "the diff -- or being refused by the gate. Widening is "
                    "not forbidden by politeness; it is refused by "
                    "recomputation",
                "awaits":
                    "the first bootstrap runs taken under the histogram "
                    "boundaries Story 10.1 installed. The band is a bound on "
                    "the per-sample |relative change| of p95 within the "
                    "selected window",
                "why_it_cannot_be_fitted_from_the_retained_runs":
                    "the retained runs' p95 series IS the interpolation "
                    "artifact -- a near-constant pinned at the first bucket's "
                    "edge -- and a constant series is MAXIMALLY STEADY by "
                    "this measure. Fitting a steadiness band to it would "
                    "calibrate the gate on exactly the data that proves "
                    "nothing, and would then pass every run including the "
                    "ones the gate exists to catch",
                "how_it_resolves":
                    "from a DECLARED TUNING RUN per runtime, fixed before the "
                    "measurements and permanently barred from contributing to "
                    "any published baseline -- the same separation the "
                    "load-profiles epic uses to keep a fitted range out of "
                    "its held-out set. A band fitted on a run that also feeds "
                    "a baseline is circular and is refused",
            },
            "minimum_window_samples": MIN_WINDOW_SAMPLES,
            "a_window_admitting_no_transition_is_undecidable":
                "fewer than two samples in the selected window means no "
                "transition was measured, and a gate that returns PASS having "
                "measured nothing is the bare assertion this record exists to "
                "remove. Such a window is UNDECIDABLE, not steady",
            "the_transition_into_the_window_counts":
                "the steady region must begin BEFORE the window opens, so a "
                "run still settling at the window's edge FAILS even when "
                "every transition strictly inside the window is within the "
                "band. A window whose first sample is the end of a jump is "
                "not a steady window. Where the window is the whole series "
                "there is no transition into it and none is required",
            "zero_reference_transitions":
                "a transition out of a zero p95 has no defined relative "
                "change. It is EXCLUDED AND COUNTED -- profiles/README.md's "
                "convention for this repository -- and reported beside the "
                "verdict, never treated as a band violation. A zero p95 is a "
                "comparable sample by the rule above, so breaking on one "
                "would make a run unpassable for a reason invisible to the "
                "reader",
            "state_while_unresolved": "UNDECIDABLE",
            "undecidable_never_passes":
                "a gate whose threshold carries no value cannot be satisfied. "
                "A baseline whose steadiness is UNDECIDABLE may NOT declare "
                "itself valid, so today no baseline can -- and therefore "
                "CAP-4's episode reset stays refused for every runtime. That "
                "consequence is published rather than engineered around: the "
                "researcher's ordering is that the reset returns only after "
                "valid baselines exist, and this is that ordering reaching "
                "one step further back than expected",
        },
        "tuning_run_bar": {
            "declared_before_any_measurement": True,
            "rule":
                "a run used to fit the steadiness band is a TUNING run and is "
                "permanently barred from contributing to any published "
                "baseline, for every runtime. A baseline naming a barred run "
                "in its evidence is refused",
            "barred_run_ids": [],
            "why_the_list_is_empty":
                "no tuning run has been taken yet. The list is declared now, "
                "before the measurements, so the bar predates the runs it "
                "bars rather than being written around whichever run turns "
                "out to be convenient",
        },
    }


# ---------------------------------------------------------------------------
# The steadiness measurement itself. Reports; never selects.
# ---------------------------------------------------------------------------

def select_window(samples, fraction=SELECTION_FRACTION):
    """The RULE. Returns the index the selected window starts at and the
    window. Takes no account of steadiness: that is the gate's business, and
    keeping them in separate functions is what makes 'the gate cannot move the
    window' checkable rather than merely promised."""
    if not samples:
        raise Refusal("the_run_carries_no_comparable_samples",
                      "a baseline cannot be computed from an empty series")
    keep = int(round(len(samples) * fraction))
    if keep < 1:
        keep = 1
    return len(samples) - keep, samples[len(samples) - keep:]


def steady_suffix(samples, band):
    """The GATE's measurement: the longest suffix over which every per-sample
    |relative change| stays within `band`. Returns `(start index, zero
    reference count)`.

    Deliberately returns an INDEX and not a window: nothing in this module may
    hand the caller a suffix that could be mistaken for a selection.

    A transition out of a ZERO reference bucket has no defined relative
    change. It is EXCLUDED AND COUNTED, which is the convention
    profiles/README.md already established for this repository -- not treated
    as a band violation. A zero p95 is a comparable sample by the registered
    rule (`p95 >= 0`), so breaking on one would convert a legitimate sample
    into unsteadiness and make the run unpassable for a reason the reader
    could not see.
    """
    if band is None:
        raise Refusal("the_steadiness_band_is_provisional",
                      "the band carries no value, so steadiness is "
                      "UNDECIDABLE and no baseline can pass the gate")
    if len(samples) < 2:
        return 0, 0
    start = len(samples) - 1
    zeros = 0
    i = len(samples) - 1
    while i > 0:
        prev, cur = samples[i - 1], samples[i]
        if prev == 0:
            zeros += 1
        elif abs(cur - prev) / abs(prev) > band:
            break
        start = i - 1
        i -= 1
    return start, zeros


def relative_changes(samples):
    """Every defined per-sample |relative change| in order, and the count of
    zero-reference transitions excluded. Same convention as the gate: a
    transition out of a zero reference has no defined relative change and is
    EXCLUDED AND COUNTED, never treated as a violation or as a zero."""
    out, zeros = [], 0
    for i in range(1, len(samples)):
        prev, cur = samples[i - 1], samples[i]
        if prev == 0:
            zeros += 1
            continue
        out.append(abs(cur - prev) / abs(prev))
    return out, zeros


def window_range(window):
    """(max - min) / min over a window. The statistic the step bound cannot
    see: a window that walks steadily from one level to another passes a
    per-step bound with room to spare, and a baseline then takes the mean of
    two different regimes."""
    if not window:
        raise Refusal("the_run_carries_no_comparable_samples",
                      "a baseline cannot be computed from an empty series")
    lo, hi = min(window), max(window)
    if lo <= 0:
        return None
    return (hi - lo) / lo


def window_diagnostics(samples):
    """What the step-size criterion CANNOT see, measured over the selected
    window. Diagnostics only: nothing here gates anything, and nothing here
    selects a window.

    Two blind spots motivate this, both identified before any band was
    registered:

    * GRADUAL DRIFT. The criterion bounds each per-sample |relative change|,
      so a window that walks steadily from one level to another passes with
      room to spare -- go-tuning-r2 spanned 0.2419..0.3104 ms, a 28% range,
      with no step above 0.45%. A window that drifts that far is not steady
      in any sense a baseline should be computed from, and the mean the
      baseline takes of it is a mean of two different regimes.
    * OUTLIER SENSITIVITY. The band is fitted from a MAXIMUM, which is the
      most outlier-sensitive statistic there is. One scrape glitch or one GC
      pause in a tuning window sets that runtime's band for every baseline
      afterwards, so how far the maximum sits above the rest of the
      distribution has to be visible.
    """
    start, window = select_window(samples)
    changes, zeros = relative_changes(window)
    n = len(window)
    out = {
        "selected_window_start_index": start,
        "selected_window_samples": n,
        "transitions_measured": len(changes),
        "zero_reference_transitions": zeros,
    }
    if not changes:
        return out
    ordered = sorted(changes, reverse=True)
    top = ordered[0]
    second = ordered[1] if len(ordered) > 1 else 0.0
    rest = ordered[1:] or [0.0]
    out["step_max"] = top
    out["step_second_max"] = second
    out["step_median"] = sorted(changes)[len(changes) // 2]
    out["step_p99"] = ordered[max(0, int(round(len(ordered) * 0.01)) - 1)]
    # How much of the band one single transition is responsible for.
    out["max_over_second_max"] = (top / second) if second > 0 else None
    out["max_over_median"] = ((top / out["step_median"])
                              if out["step_median"] > 0 else None)
    out["band_if_top_transition_dropped"] = second * BAND_MARGIN
    out["transitions_above_half_the_max"] = sum(1 for c in changes
                                                if c >= top / 2.0)

    # Drift: what a step-size bound is blind to.
    lo, hi = min(window), max(window)
    out["window_min"] = lo
    out["window_max"] = hi
    out["range_relative"] = ((hi - lo) / lo) if lo > 0 else None
    first, last = window[0], window[-1]
    out["net_drift_relative"] = ((last - first) / first) if first > 0 else None
    # Half-to-half shift: a blunt, robust trend indicator that needs no fit.
    half = n // 2
    if half >= 1:
        a = sum(window[:half]) / half
        b = sum(window[half:]) / (n - half)
        out["first_half_mean"] = a
        out["second_half_mean"] = b
        out["half_to_half_relative"] = ((b - a) / a) if a > 0 else None
    # Of the steps that moved at all, what fraction moved the same way --
    # separates a systematic walk from symmetric noise.
    signs = [1 if window[i] > window[i - 1] else
             (-1 if window[i] < window[i - 1] else 0)
             for i in range(1, n)]
    moved = [x for x in signs if x != 0]
    if moved:
        up = sum(1 for x in moved if x > 0)
        out["monotone_fraction"] = max(up, len(moved) - up) / len(moved)
    return out


def fit_band(samples, margin):
    """Fit a steadiness band from ONE tuning run's series, by the declared
    procedure. Returns the fit with every intermediate figure, so a reader can
    see what the band was derived from rather than only the result.

    The statistic is the MAXIMUM over the tuning run's SELECTED WINDOW,
    because that is the statistic the gate enforces. Fitting on a percentile
    and enforcing a maximum would admit a band that the very run it was
    fitted from violates.
    """
    if margin is None:
        raise Refusal(
            "the_band_margin_is_provisional",
            "the fitting procedure's margin carries no value, so no band can "
            "be fitted. It awaits researcher ratification and must not be "
            "defaulted: a margin chosen to make a run pass is the retrofit "
            "this procedure exists to prevent")
    if margin < 1:
        raise Refusal(
            "the_band_margin_is_below_one",
            "a margin of %r would fit a band TIGHTER than the tuning run's "
            "own maximum, so the run the band was fitted from would violate "
            "it" % margin)
    start, window = select_window(samples)
    if len(window) < MIN_WINDOW_SAMPLES:
        raise Refusal(
            "the_tuning_window_admits_no_transition",
            "the tuning run's selected window holds %d sample(s), so there is "
            "no transition to fit a band from" % len(window))
    changes, zeros = relative_changes(window)
    if not changes:
        raise Refusal(
            "the_tuning_window_has_no_defined_transition",
            "every transition in the tuning run's selected window is out of a "
            "zero reference, so no relative change is defined and no band can "
            "be fitted from it")
    observed = max(changes)
    return {
        "selected_window_start_index": start,
        "selected_window_samples": len(window),
        "transitions_measured": len(changes),
        "zero_reference_transitions": zeros,
        "observed_max_relative_change": observed,
        "margin": margin,
        "band": observed * margin,
    }


def steadiness(samples, band, range_bound=None):
    """What the gate reports for one run. `state` is the verdict; `passes` is
    never true while the band is provisional.

    Two properties this makes checkable rather than promised:

    * The gate NEVER moves the window. It reads the index the rule chose and
      reports on it; a FAIL means the run is re-run, not re-selected.
    * A window admitting no transition cannot PASS. Fewer than two samples
      means nothing was measured, and a gate that returns PASS when it
      measured nothing is the bare assertion this whole story exists to
      remove.
    """
    sel_start, window = select_window(samples)
    base = {
        "selected_window_start_index": sel_start,
        "selected_window_samples": len(window),
        "band": band,
    }
    if band is None:
        base.update({
            "state": "UNDECIDABLE", "passes": False,
            "why": "the steadiness band is provisional and carries no value",
            "steady_suffix_start_index": None,
            "zero_reference_transitions": None,
        })
        return base
    if len(window) < MIN_WINDOW_SAMPLES:
        base.update({
            "state": "UNDECIDABLE", "passes": False,
            "why": ("the selected window holds %d sample(s) and admits no "
                    "transition, so its steadiness was not measured. A window "
                    "that cannot be measured does not pass"
                    % len(window)),
            "steady_suffix_start_index": None,
            "zero_reference_transitions": None,
        })
        return base
    # AMENDMENT (2026-12-22, researcher instruction): a second, independent
    # bound on the window's RANGE. The step bound is blind to gradual drift --
    # measured on the tuning runs, java's selected window spanned 37% with a
    # net drift of only 3.3%, and any monotone walk large enough to matter
    # shows up in range even when no single step does. Both bounds must pass;
    # neither substitutes for the other. A separate drift bound would be
    # redundant, since a drift of X% implies a range of at least X%, so drift
    # is reported as a diagnostic beside this rather than gated twice.
    rng = window_range(window)
    if range_bound is not None and rng is not None and rng > range_bound:
        base.update({
            "state": "FAIL", "passes": False,
            "why": ("the selected window spans %.4g (max/min - 1) and the "
                    "range bound is %.4g. Every per-sample step may be "
                    "within the step bound and the window still walk this "
                    "far: a baseline computed from it would average two "
                    "different regimes. The window is NOT re-selected and "
                    "the bound is NOT widened: this run needs re-running"
                    % (rng, range_bound)),
            "steady_suffix_start_index": None,
            "zero_reference_transitions": None,
            "window_range": rng,
            "range_bound": range_bound,
            "failed_bound": "range",
        })
        return base
    steady_start, zeros = steady_suffix(samples, band)
    # The transition INTO the window counts. A run still settling at the
    # window's edge is exactly what this gate is for, so the steady region
    # must have begun BEFORE the window opened -- except where the window is
    # the whole series and there is no transition into it.
    required = max(0, sel_start - 1)
    passes = steady_start <= required
    base.update({
        "state": "PASS" if passes else "FAIL",
        "passes": passes,
        "why": ("every transition inside the selected window, and the "
                "transition into it, is within the band"
                if passes else
                "the selected window contains a transition outside the band "
                "(or opens on one), so the window the rule selected was not "
                "steady. The window is NOT re-selected: this run needs "
                "re-running"),
        "steady_suffix_start_index": steady_start,
        "zero_reference_transitions": zeros,
        "window_range": rng,
        "range_bound": range_bound,
        "failed_bound": None if passes else "step",
    })
    return base


# ---------------------------------------------------------------------------
# Registration -- the convention profiles/criteria.py established.
# ---------------------------------------------------------------------------

def _condition(reference_load, cond_id):
    """One binding condition, by id. By POSITION it was silently wrong the
    moment a condition is added or reordered, and this one carries the knee
    caveat -- the guard on the extrapolated ceiling a sweep is most likely to
    reach for."""
    for c in reference_load["binding_conditions"]:
        if c["id"] == cond_id:
            return c
    raise Refusal("a_declared_binding_condition_is_missing",
                  "the reference load declares no condition %r, so the "
                  "document cannot be rendered from it" % cond_id)


def sentence(text):
    """Upper-case the first letter and leave the rest alone.

    NOT str.capitalize(), which lower-cases the whole remainder: it published
    `ad-29`, `cap-8` and `like-for-like` into RECORDS.md, and an identifier
    that has been case-folded is no longer greppable against the documents
    that define it."""
    return text[:1].upper() + text[1:]


def canonical(obj):
    return json.dumps(obj, sort_keys=True, separators=(",", ":"),
                      ensure_ascii=False)


def content_hash(registered):
    body = {k: v for k, v in registered.items() if k != "registration"}
    return hashlib.sha256(canonical(body).encode("utf-8")).hexdigest()


def monitoring_configuration():
    """The monitoring configuration in force, recorded so a baseline can bind
    to it. Derived from the Go middleware's own declaration rather than
    restated, so regenerating this artifact is REQUIRED after any boundary
    change -- which is the gate that stops a baseline outliving its resolution.

    The hash is also the one fixed point where the Go and Python
    implementations of the canonical form are compared: a Go test and a Python
    test each assert their own computation against this committed value, so the
    two algorithms cannot drift apart silently."""
    b = exported_boundaries()
    return {
        "histogram_boundaries_seconds": b,
        "histogram_boundaries_canonical": canonical_boundaries(b),
        "histogram_boundaries_sha256": boundaries_sha256(b),
        "canonical_form":
            "whole microseconds, ascending, comma-joined. Integers "
            "deliberately: Go's 'f' verb and Python's repr disagree on the "
            "shortest round-tripping form of 5e-05, the first boundary here, "
            "and a hash that depends on which language rendered it is not a "
            "hash of the configuration",
        "read_from": "internal/metricsmw/metricsmw.go",
        "why_recorded_here":
            "a baseline binds to the boundaries it was measured under. "
            "Recording them in the registered artifact means a boundary "
            "change moves this artifact's content hash, so every baseline "
            "citing the old hash is invalidated by regeneration rather than "
            "by anyone remembering to re-check",
    }


def build():
    return {
        "reference_load": reference_load(),
        "steady_state_selection": steady_state_selection(),
        "monitoring_configuration": monitoring_configuration(),
    }


def register(registered):
    registered["registration"] = {
        "content_sha256": content_hash(registered),
        "hashed_over":
            "this artifact with the `registration` block removed, serialized "
            "with sorted keys and no insignificant whitespace, so the hash is "
            "a function of content rather than of serialization and any "
            "reader can recompute it",
        "why_one_hash":
            "the reference load and the selection rule register together. A "
            "reference load means nothing without the rule that says which "
            "samples are measured at it, and the rule means nothing without "
            "the load it selects under, so no consumer can pair one version "
            "of the load with another version of the rule",
        "fixed_before":
            "any baseline is measured. The rule, the gate and the tuning-run "
            "bar all predate Story 10.4's measurements, which is the property "
            "that makes the rule a RULE: a selection rule written after the "
            "numbers arrive can be chosen to suit them",
    }
    return registered


def run_runtime(run_id):
    """The runtime a run was taken on, read out of its own record's declared
    conditions. Derived, never taken from a baseline's word for itself: the
    runtime decides which band judges the run, so a claimed runtime would let
    a run be judged by another runtime's band."""
    rec = _run_record(run_id)
    for cond in str(rec.get("conditions", "")).split(","):
        cond = cond.strip()
        if cond.startswith("runtime-"):
            return cond[len("runtime-"):]
    raise Refusal("a_named_run_declares_no_runtime",
                  "run %r records no `runtime-<name>` among its conditions, "
                  "so the band that judges it cannot be identified" % run_id)


def fit_band_across(run_series, margin):
    """Fit one runtime's band from its TWO tuning runs.

    Combined by MAXIMUM across the runs, not by the mean of their maxima: the
    gate enforces a maximum, so combining by mean would admit a band that one
    of the two runs it was fitted from violates. The spread between the two is
    reported, because it is the measured evidence that justifies a margin of
    1.5 rather than the ~2 a single realisation would need.
    """
    if len(run_series) != TUNING_RUNS_PER_RUNTIME:
        raise Refusal(
            "a_runtime_does_not_have_its_two_tuning_runs",
            "the procedure fits each runtime's band from %d independent "
            "tuning runs and %d were supplied. Two is what makes the margin "
            "defensible by measurement; one would need a larger margin and a "
            "weaker justification"
            % (TUNING_RUNS_PER_RUNTIME, len(run_series)))
    fits = {}
    for run_id, samples in sorted(run_series.items()):
        f = fit_band(samples, margin)
        fits[run_id] = f
    maxima = {r: f["observed_max_relative_change"] for r, f in fits.items()}
    combined = max(maxima.values())
    ranges = {r: window_range(select_window(sm)[1])
              for r, sm in sorted(run_series.items())}
    usable = [v for v in ranges.values() if v is not None]
    combined_range = max(usable) if usable else None
    lo, hi = min(maxima.values()), max(maxima.values())
    return {
        "per_run": fits,
        "observed_maxima": maxima,
        "combined_max": combined,
        # The measured justification for the margin. Reported whatever it is:
        # a wide spread is evidence AGAINST this margin and must be visible,
        # not smoothed away.
        "spread_absolute": hi - lo,
        "spread_relative": ((hi - lo) / lo) if lo > 0 else None,
        "margin": margin,
        "band": combined * margin,
        "observed_ranges": ranges,
        "combined_range": combined_range,
        "range_bound": (combined_range * margin
                        if combined_range is not None else None),
    }


def _pooled_window(run_ids, key):
    """The pooled selected windows of several runs, for one sample field.

    Pooled by concatenation, each run contributing its OWN last 40% -- which
    is what `the two runs that pool into one baseline each contribute their
    own last 40%` means, and what reproduces the committed baselines: the two
    2026-10-27 Go runs pool to exactly 192 samples and their mean
    servedRatePerCPU is 3505.1644, which go.yaml states as 3505.2."""
    out = []
    for run_id in sorted(run_ids):
        series = _comparable_series(run_id, key)
        out.extend(select_window(series)[1])
    return out


def derive_baseline(registered, runtime):
    """Derive one runtime's warm baseline from its two baseline runs.

    Computes, never accepts: both figures are the MEAN of the pooled selected
    window, the convention the committed baselines were produced under and
    which this reproduces exactly. The steadiness gate is applied to each run
    first, and a run that fails it stops the derivation -- the run is re-run,
    the band is not widened and the window is not re-selected.
    """
    band_block = registered["steady_state_selection"]["gate"]["band"]
    if not band_block.get("resolved"):
        raise Refusal(
            "no_baseline_can_be_derived_while_the_band_is_provisional",
            "the steadiness band carries no value, so no run's window can be "
            "judged steady and no baseline may be stamped valid")
    bands = band_block.get("fitted_values_per_runtime") or {}
    if runtime not in bands:
        raise Refusal(
            "no_band_is_registered_for_this_runtime",
            "runtime %r has no band of its own, and another runtime's band is "
            "NOT a substitute" % runtime)
    band = bands[runtime]
    range_bound = (band_block.get("fitted_range_bounds_per_runtime")
                   or {}).get(runtime)
    barred = set((registered["steady_state_selection"]["tuning_run_bar"]
                  ["barred_run_ids"]) or [])
    ratified = registered["reference_load"][
        "value_per_pod_requests_per_second"]

    candidates = []
    for run_id in sorted(os.listdir(RUNS)):
        if not os.path.isfile(os.path.join(RUNS, run_id, "run.json")):
            continue
        if run_id in barred:
            continue
        rec = _run_record(run_id)
        if rec.get("mode") != "bootstrap" or rec.get("offered_rate") != ratified:
            continue
        conds = [c.strip() for c in str(rec.get("conditions", "")).split(",")]
        if "tuning-run" in conds or "baseline-run" not in conds:
            continue
        if run_runtime(run_id) != runtime:
            continue
        candidates.append(run_id)

    if len(candidates) != 2:
        raise Refusal(
            "a_runtime_does_not_have_its_two_baseline_runs",
            "runtime %r has %d run(s) declaring `baseline-run` at the "
            "ratified load and outside the tuning bar (%r); a baseline pools "
            "exactly two" % (runtime, len(candidates), candidates))

    gate = {}
    for run_id in candidates:
        v = steadiness(_comparable_series(run_id), band, range_bound)
        gate[run_id] = v
        if not v["passes"]:
            raise Refusal(
                "a_baseline_run_is_not_steady_over_its_selected_window",
                "run %r failed the %s bound: %s. The run is re-run and is "
                "RETAINED; no bound is widened and no window is re-selected"
                % (run_id, v.get("failed_bound"), v["why"]))

    p95 = _pooled_window(candidates, "p95_latency_ms")
    rate = _pooled_window(candidates, "served_rate_per_cpu")
    rec0 = _run_record(candidates[0])
    return {
        "runtime": runtime,
        "runs": candidates,
        "band": band,
        "gate": gate,
        "sample_count": len(p95),
        "p95_latency_ms": round(sum(p95) / len(p95), 4),
        "served_rate_per_cpu": round(sum(rate) / len(rate), 1),
        "image_digest": rec0.get("image_digest"),
        "cpu_limit": rec0.get("cpu_limit"),
        "per_pod_rate": ratified,
    }


def baseline_yaml(derived, registered):
    """The `validity` block for a derived baseline, as YAML.

    Emitted by the tool rather than hand-written, because every field in it
    is checked by recomputation and a hand-typed one is a transcription error
    waiting to be caught by the gate instead of by the author."""
    h = registered["registration"]["content_sha256"]
    buckets = registered["monitoring_configuration"][
        "histogram_boundaries_sha256"]
    cond = registered["reference_load"]["condition_set"]
    lines = [
        "  validity:",
        "    evidence:",
        "      runs:",
    ]
    for r in derived["runs"]:
        lines.append('        - "%s"' % r)
    lines += [
        "      sampleCount: %d" % derived["sample_count"],
        '      selectionRuleSha256: "%s"' % h,
        '      steadinessState: "PASS"',
        "    measuredUnder:",
        '      histogramBucketsSha256: "%s"' % buckets,
        '      cpuLimit: "%s"' % cond["cpu_limit"],
        '      memoryLimit: "%s"' % cond["memory_limit"],
        "      perPodRate: %g" % derived["per_pod_rate"],
        '      imageDigest: "%s"' % derived["image_digest"],
        '      referenceLoadSha256: "%s"' % h,
    ]
    return "\n".join(lines) + "\n"


def apply_baseline(path, derived, registered):
    """Write one derived baseline into its thresholds file, surgically.

    Line-targeted rather than a YAML round trip: these files carry more
    explanatory comment than data -- the whole SUPERSEDED header, the reason
    each figure is what it is -- and a round trip would discard all of it.
    """
    with open(path) as fh:
        lines = fh.read().split("\n")
    out, in_baseline, replaced = [], False, set()
    i = 0
    while i < len(lines):
        line = lines[i]
        if line.startswith("warmBaseline:"):
            in_baseline = True
            out.append(line)
            i += 1
            continue
        if in_baseline and line and not line.startswith((" ", "\t", "#")):
            # left the block: emit the validity block before whatever follows
            out.append(baseline_yaml(derived, registered).rstrip("\n"))
            replaced.add("validity")
            in_baseline = False
            out.append(line)
            i += 1
            continue
        if in_baseline:
            stripped = line.strip()
            if stripped.startswith("p95LatencyMs:"):
                out.append("  p95LatencyMs: %.4f" % derived["p95_latency_ms"])
                replaced.add("p95LatencyMs")
                i += 1
                continue
            if stripped.startswith("p95LatencyMsValid:"):
                out.append("  p95LatencyMsValid: true")
                replaced.add("p95LatencyMsValid")
                i += 1
                continue
            if stripped.startswith("servedRatePerCPU:"):
                out.append("  servedRatePerCPU: %.1f"
                           % derived["served_rate_per_cpu"])
                replaced.add("servedRatePerCPU")
                i += 1
                continue
            if stripped.startswith("recordedFrom:"):
                out.append('  recordedFrom: "%s (pooled selected windows; '
                           '%s catalog, image %s, %g req/s, %s)"'
                           % (" + ".join(derived["runs"]), derived["runtime"],
                              derived["image_digest"], derived["per_pod_rate"],
                              derived["cpu_limit"]))
                replaced.add("recordedFrom")
                i += 1
                continue
            if stripped.startswith("validity:"):
                # drop any existing block; it is re-emitted from the fit
                i += 1
                while i < len(lines) and (lines[i].startswith("    ")
                                          or lines[i].strip() == ""):
                    i += 1
                continue
        out.append(line)
        i += 1
    if in_baseline:
        out.append(baseline_yaml(derived, registered).rstrip("\n"))
        replaced.add("validity")
    required = {"p95LatencyMs", "p95LatencyMsValid", "servedRatePerCPU",
                "recordedFrom", "validity"}
    missing = sorted(required - replaced)
    if missing:
        raise Refusal(
            "the_thresholds_file_was_not_fully_updated",
            "%s: these fields were not written (%s), so the file would be "
            "left half-stamped -- refusing rather than writing a baseline "
            "whose figures and evidence disagree" % (path, ", ".join(missing)))
    with open(path, "w") as fh:
        fh.write("\n".join(out))
    return sorted(replaced)


def discover_tuning_runs():
    """Every run whose OWN record declares it a tuning run, grouped by
    runtime. Read from the records rather than passed on a command line, so a
    run cannot be quietly included or excluded by whoever types the command."""
    found = {}
    if not os.path.isdir(RUNS):
        return found
    for run_id in sorted(os.listdir(RUNS)):
        path = os.path.join(RUNS, run_id, "run.json")
        if not os.path.isfile(path):
            continue
        with open(path) as fh:
            rec = json.load(fh)
        conds = [c.strip() for c in str(rec.get("conditions", "")).split(",")]
        if "tuning-run" not in conds:
            continue
        found.setdefault(run_runtime(run_id), []).append(run_id)
    return found


def register_band(registered):
    """Fit every runtime's band from its own tuning runs and return the fit.

    The values are COMPUTED here and never typed. A band reaches the record
    only through this path, and the guard then recomputes it on every gate
    run, so the only way to change a band is to change the runs it is fitted
    from."""
    if registered["steady_state_selection"]["gate"]["band"].get("resolved"):
        raise Refusal(
            "the_band_is_already_registered",
            "a band is already fitted and registered. Re-fitting it is how a "
            "band gets widened to clear a baseline run that failed the gate, "
            "which is the retrofit this record forbids. If the band must "
            "genuinely change, delete band.json in a commit that says why, so "
            "the change is visible rather than silent")
    proc = (registered["steady_state_selection"]["gate"]
            ["band_fitting_procedure"])
    margin = proc["margin"]["value"]
    discovered = discover_tuning_runs()
    if not discovered:
        raise Refusal(
            "no_tuning_run_declares_itself",
            "no run under calibration/runs declares `tuning-run` among its "
            "conditions, so there is nothing to fit a band from")
    per_runtime, per_range, detail, fitted_from = {}, {}, {}, []
    for runtime, runs in sorted(discovered.items()):
        series = {r: _comparable_series(r) for r in runs}
        fit = fit_band_across(series, margin)
        per_runtime[runtime] = fit["band"]
        per_range[runtime] = fit["range_bound"]
        detail[runtime] = {
            "runs": sorted(runs),
            "observed_maxima": fit["observed_maxima"],
            "combined_max": fit["combined_max"],
            "observed_ranges": fit["observed_ranges"],
            "combined_range": fit["combined_range"],
            "range_bound": fit["range_bound"],
            "spread_absolute": fit["spread_absolute"],
            "spread_relative": fit["spread_relative"],
            "band": fit["band"],
        }
        fitted_from.extend(sorted(runs))
    return {
        "resolved": True,
        # The single `value` is the TIGHTEST of the four, kept only so a
        # reader of one number is not misled into thinking it governs: the
        # gate reads fitted_values_per_runtime and nothing else.
        "value": min(per_runtime.values()),
        "fitted_values_per_runtime": per_runtime,
        "fitted_range_bounds_per_runtime": per_range,
        "fitted_from": sorted(fitted_from),
        "fit_detail": detail,
        # Every run the band was fitted from is barred from every published
        # baseline, in the same write that registers the band -- not in a
        # later step somebody could forget.
        "barred_run_ids": sorted(fitted_from),
    }


def verify_band_provenance(registered):
    """THE ANTI-RETROFIT GUARD.

    A registered band is recomputed from the tuning runs it names and refused
    when it does not match -- the same way a baseline's sample count is
    recomputed rather than trusted. The consequence is mechanical rather than
    procedural: a band cannot be widened to make a failing baseline run pass
    without changing the runs named in `fitted_from`, which is visible in both
    the record and the diff. Widening is not discouraged here. It is refused.
    """
    sel = registered["steady_state_selection"]
    band = sel["gate"]["band"]
    proc = sel["gate"]["band_fitting_procedure"]
    margin = proc["margin"]["value"]
    checks = []

    if not band.get("resolved"):
        # Nothing is fitted, so nothing may be carried as if it were.
        if band.get("value") is not None:
            raise Refusal(
                "an_unresolved_band_carries_a_value",
                "the band is declared unresolved and carries %r. A "
                "provisional threshold with a number in it is the hole this "
                "whole record exists to close" % band["value"])
        if band.get("fitted_from"):
            raise Refusal(
                "an_unresolved_band_names_tuning_runs",
                "the band is unresolved but names %r as the runs it was "
                "fitted from" % band["fitted_from"])
        if band.get("fitted_values_per_runtime"):
            raise Refusal(
                "an_unresolved_band_carries_per_runtime_values",
                "the band is unresolved but carries per-runtime values %r"
                % sorted(band["fitted_values_per_runtime"]))
        checks.append(("ok", "the band is provisional and carries no value, "
                             "no tuning runs and no per-runtime figures"))
        return checks

    if margin is None:
        raise Refusal(
            "a_resolved_band_rests_on_a_provisional_margin",
            "the band is resolved but the fitting procedure's margin carries "
            "no value, so the band cannot have been fitted by the declared "
            "procedure")
    fitted_from = band.get("fitted_from") or []
    if not fitted_from:
        raise Refusal(
            "a_resolved_band_names_no_tuning_runs",
            "a band that names no run it was fitted from cannot be "
            "recomputed, and a band that cannot be recomputed can be widened "
            "silently -- which is the retrofit this guard refuses")
    per_runtime = band.get("fitted_values_per_runtime") or {}

    # Recompute each runtime's band from that runtime's own tuning run.
    by_runtime = {}
    for run_id in sorted(fitted_from):
        by_runtime.setdefault(run_runtime(run_id), {})[run_id] = \
            _comparable_series(run_id)

    recomputed = {}
    for runtime, series in sorted(by_runtime.items()):
        fit = fit_band_across(series, margin)
        recomputed[runtime] = {"runs": sorted(series), "band": fit["band"],
                               "observed": fit["combined_max"],
                               "range_bound": fit["range_bound"],
                               "spread": fit["spread_relative"]}

    for runtime, got in sorted(recomputed.items()):
        if runtime not in per_runtime:
            raise Refusal(
                "a_fitted_runtime_carries_no_band",
                "tuning runs %r fit runtime %r and the record carries no "
                "band for it" % (got["runs"], runtime))
        stated = per_runtime[runtime]
        if not _close(stated, got["band"]):
            raise Refusal(
                "a_registered_band_does_not_recompute",
                "runtime %r carries band %r and its tuning runs %r "
                "recompute to %r by the declared procedure (max %r x margin "
                "%r). A band that does not recompute from the runs it names "
                "has been edited, and editing it is how a failing baseline "
                "run is made to pass"
                % (runtime, stated, got["runs"], got["band"],
                   got["observed"], margin))
    # The range bound is recomputed too, or half the amended criterion could
    # be widened silently while the other half still checked out.
    per_range = band.get("fitted_range_bounds_per_runtime") or {}
    for runtime, got in sorted(recomputed.items()):
        want = got["range_bound"]
        if runtime not in per_range:
            raise Refusal(
                "a_fitted_runtime_carries_no_range_bound",
                "runtime %r carries a step band and no range bound. Both "
                "halves of the amended criterion are required: the step "
                "bound alone is blind to gradual drift" % runtime)
        if want is None:
            continue
        if not _close(per_range[runtime], want):
            raise Refusal(
                "a_registered_range_bound_does_not_recompute",
                "runtime %r carries range bound %r and its tuning runs %r "
                "recompute to %r. A bound that does not recompute from the "
                "runs it names has been edited"
                % (runtime, per_range[runtime], got["runs"], want))

    extra = sorted(set(per_runtime) - set(recomputed))
    if extra:
        raise Refusal(
            "a_carried_band_names_no_tuning_run",
            "the record carries bands for %r and no tuning run in "
            "`fitted_from` fits them, so those figures recompute from nothing"
            % extra)
    checks.append(("ok", "every registered band recomputes from the tuning "
                         "run it names (%s)"
                         % ", ".join("%s=%.6g" % (r, v["band"])
                                     for r, v in sorted(recomputed.items()))))
    return checks


def _close(a, b, tol=1e-12):
    return abs(float(a) - float(b)) <= tol * max(1.0, abs(float(b)))


def verify_registration(registered):
    if "registration" not in registered:
        raise Refusal("the_artifact_carries_no_registration_block",
                      "it cannot be verified")
    block = registered["registration"]
    if "content_sha256" not in block:
        raise Refusal("the_registration_block_carries_no_content_sha256",
                      "it cannot be verified")
    stated, actual = block["content_sha256"], content_hash(registered)
    if stated != actual:
        raise Refusal(
            "the_artifact_was_edited_after_registration",
            "it states content hash %s and hashes to %s. Regenerate it rather "
            "than editing it" % (stated, actual))
    return actual


# ---------------------------------------------------------------------------
# The histogram boundaries a baseline binds to.
# ---------------------------------------------------------------------------
#
# The canonical form is the boundaries in WHOLE MICROSECONDS, ascending, joined
# by commas. Integers, deliberately: this repository has already been bitten by
# Go's 'f' verb and Python's repr disagreeing on a float's shortest
# round-tripping form (they diverge at 5e-05, which is the very first boundary
# here), and a hash that depends on which language rendered it is not a hash of
# the configuration. A boundary that is not a whole number of microseconds is
# refused rather than rounded, because rounding one would silently make two
# different configurations hash the same.

GO_BUCKETS = os.path.join(REPO, "internal", "metricsmw", "metricsmw.go")

# The fitted bands live in their own committed artifact, read back by build().
# Without this, regenerating records.json would silently WIPE a fitted band --
# and a band that vanishes on --write is a band nobody can rely on.
BAND_FIT = os.path.join(HERE, "band.json")


def load_band_fit():
    if not os.path.isfile(BAND_FIT):
        return None
    with open(BAND_FIT) as fh:
        return json.load(fh)


def canonical_boundaries(seconds):
    micros = []
    for v in seconds:
        scaled = v * 1_000_000
        rounded = round(scaled)
        if abs(scaled - rounded) > 1e-6:
            raise Refusal(
                "a_boundary_is_not_a_whole_number_of_microseconds",
                "%r is %r microseconds. Rounding it would make two different "
                "configurations hash the same" % (v, scaled))
        micros.append(int(rounded))
    for i in range(1, len(micros)):
        # STRICTLY ascending, as metricsmw's Go guard is. Comparing against
        # sorted() accepted duplicates, which Go panics on -- so the two
        # canonicalisers disagreed on a configuration neither should accept,
        # and the shared-hash fixed point could not see it because it only
        # compares them on the current list.
        if micros[i] <= micros[i - 1]:
            raise Refusal(
                "the_boundaries_are_not_ascending",
                "boundary %d (%d us) does not exceed boundary %d (%d us): "
                "boundaries must be strictly ascending"
                % (i, micros[i], i - 1, micros[i - 1]))
    return ",".join(str(m) for m in micros)


def boundaries_sha256(seconds):
    return hashlib.sha256(
        canonical_boundaries(seconds).encode("utf-8")).hexdigest()


def exported_boundaries():
    """Read the boundaries the Go middleware compiles in. The same regex shape
    `test_calibration.py` uses to hold all four runtimes to one list, which is
    why ONE recorded boundary hash is sufficient for all four: if that parity
    ever broke, check-calibration fails before any baseline is consulted."""
    try:
        src = open(GO_BUCKETS).read()
    except OSError as exc:
        raise Refusal("the_exported_boundaries_cannot_be_read",
                      "%s could not be read (%s), so the boundaries a "
                      "baseline binds to cannot be derived from the binary's "
                      "own declaration" % (GO_BUCKETS, exc))
    m = re.search(r"bucketBoundaries\s*=\s*\[\]float64\{(.*?)\}", src, re.S)
    if not m:
        raise Refusal("the_exported_boundaries_cannot_be_read",
                      "no Buckets literal in %s" % GO_BUCKETS)
    body = re.sub(r"//[^\n]*", "", m.group(1))
    return [float(x) for x in re.findall(r"[0-9.eE+-]+", body)]


# ---------------------------------------------------------------------------
# Verifying one threshold file's validity claim.
# ---------------------------------------------------------------------------
#
# Presence earns nothing. This repository's pitfall list names the failure:
# "A refusal for an unresolvable field path is not a test that the paths
# resolve." Every claim below is checked by resolving a record or recomputing a
# figure, and the suite includes cases where the records and the claim disagree.

REQUIRED_EVIDENCE = ("runs", "sampleCount", "selectionRuleSha256",
                     "steadinessState")
REQUIRED_MEASURED_UNDER = ("histogramBucketsSha256", "cpuLimit", "memoryLimit",
                           "perPodRate", "imageDigest",
                           "referenceLoadSha256")


def _check_run_id(run_id):
    """A run id is a DIRECTORY NAME, never a path. Without this a baseline
    naming `../outside` could point at a record outside the runs tree, and
    this is the implementation `make verify` runs -- so the weaker of the two
    would have been the gate. internal/warmjudge/evidence.go refuses the same
    set; the two must not diverge."""
    if (not run_id or run_id in (".", "..")
            or "/" in run_id or "\\" in run_id):
        raise Refusal("a_run_id_is_not_a_path",
                      "%r is not a run id: a run id names a directory under "
                      "calibration/runs and may not reach outside it" % run_id)


def _run_record(run_id):
    _check_run_id(run_id)
    path = os.path.join(RUNS, run_id, "run.json")
    if not os.path.isdir(os.path.join(RUNS, run_id)):
        raise Refusal("a_named_run_does_not_resolve",
                      "evidence names run %r and no such run directory "
                      "exists under calibration/runs. A run id is not "
                      "evidence until it resolves" % run_id)
    if not os.path.isfile(path):
        raise Refusal("a_named_run_carries_no_record",
                      "run %r has a directory but no run.json" % run_id)
    with open(path) as fh:
        return json.load(fh)


def _comparable_series(run_id, key="p95_latency_ms"):
    """The run's comparable p95 samples, in order. The series the selection
    rule is applied to and the steadiness gate is measured over."""
    _check_run_id(run_id)
    d = os.path.join(RUNS, run_id)
    names = sorted(f for f in os.listdir(d)
                   if f.startswith("scaleout-samples") and f.endswith(".jsonl"))
    if not names:
        raise Refusal("a_named_run_carries_no_sample_series",
                      "run %r has no scaleout-samples*.jsonl, so its sample "
                      "count cannot be recomputed and the stated one cannot "
                      "be trusted" % run_id)
    series = []
    for name in names:
        with open(os.path.join(d, name)) as fh:
            for lineno, line in enumerate(fh, 1):
                line = line.strip()
                if not line:
                    continue
                try:
                    row = json.loads(line)
                except ValueError:
                    # Skip, as the Go reader does. A malformed line must not
                    # crash the gate, and the two readers must agree on what
                    # they ignore.
                    continue
                rate = row.get("served_rate_per_cpu")
                p95 = row.get("p95_latency_ms")
                if rate is None or p95 is None:
                    continue
                # Comparability is defined by BOTH signals, whichever field
                # is being read, so the selected window is the same set of
                # samples for p95 and for served rate. Defining it per field
                # would let the two figures of one baseline come from two
                # different windows.
                if rate > 0 and p95 >= 0:
                    value = row.get(key)
                    if value is None:
                        continue
                    series.append(value)
    return series


def _selected_count(run_id, fraction=SELECTION_FRACTION):
    """The count the REGISTERED RULE selects, not the run's total.

    This distinction is the whole point and it was wrong first time round: the
    two committed Go bootstrap runs carry 240 comparable samples each, 480
    together, while the baselines they produced were pooled from 192 -- the
    last 40% of each. A verifier recomputing the run total would therefore
    REFUSE a truthful baseline, and accept one stating 480, which is the
    opposite of binding the figure to the rule."""
    return len(select_window(_comparable_series(run_id), fraction)[1])


def _sample_count(run_id):
    """The run's total comparable samples. Kept for reporting; it is NOT what
    a baseline's sampleCount is checked against -- see _selected_count."""
    d = os.path.join(RUNS, run_id)
    series = [f for f in os.listdir(d) if f.startswith("scaleout-samples")
              and f.endswith(".jsonl")]
    if not series:
        raise Refusal("a_named_run_carries_no_sample_series",
                      "run %r has no scaleout-samples*.jsonl, so its sample "
                      "count cannot be recomputed and the stated one cannot "
                      "be trusted" % run_id)
    n = 0
    for name in series:
        with open(os.path.join(d, name)) as fh:
            for line in fh:
                line = line.strip()
                if not line:
                    continue
                row = json.loads(line)
                rate = row.get("served_rate_per_cpu")
                p95 = row.get("p95_latency_ms")
                if rate is None or p95 is None:
                    continue
                if rate > 0 and p95 >= 0:
                    n += 1
    return n


def verify_baseline(thresholds, registered, exported=None):
    """Verify one parsed threshold file's validity claim. Returns the list of
    checks performed, so a caller can show WHAT was verified rather than only
    that nothing raised."""
    base = thresholds.get("warmBaseline")
    if base is None:
        raise Refusal("the_file_carries_no_warm_baseline", "nothing to verify")
    valid = base.get("p95LatencyMsValid")
    if valid is None:
        raise Refusal(
            "the_baseline_does_not_declare_p95_latency_ms_valid",
            "an undeclared validity is treated as invalid, because an "
            "undeclared one must never grant authority")
    if valid is False:
        return [("skipped", "the baseline declares itself invalid, so there "
                            "is no validity claim to verify")]

    checks = []
    v = base.get("validity")
    if not isinstance(v, dict):
        raise Refusal(
            "a_valid_baseline_carries_no_validity_block",
            "p95LatencyMsValid is true but the baseline carries no evidence "
            "and no measured-under configuration. Validity is verified "
            "against records, not asserted by a boolean")
    evidence = v.get("evidence")
    measured = v.get("measuredUnder")
    if not isinstance(evidence, dict):
        raise Refusal("a_valid_baseline_carries_no_evidence",
                      "the validity block has no `evidence` half")
    if not isinstance(measured, dict):
        raise Refusal("a_valid_baseline_carries_no_measured_under",
                      "the validity block has no `measuredUnder` half")
    for k in REQUIRED_EVIDENCE:
        if k not in evidence:
            raise Refusal("the_evidence_is_incomplete",
                          "evidence.%s is missing" % k)
    for k in REQUIRED_MEASURED_UNDER:
        if k not in measured:
            raise Refusal("the_measured_under_configuration_is_incomplete",
                          "measuredUnder.%s is missing" % k)
    # Present is not the same as meaningful, and the Go half refused these
    # while this one -- the implementation `make verify` actually runs -- did
    # not. A baseline the two verifiers disagree about is worse than either.
    if not isinstance(evidence["sampleCount"], int) or \
            evidence["sampleCount"] <= 0:
        raise Refusal("the_stated_sample_count_is_not_a_positive_count",
                      "evidence.sampleCount is %r" % evidence["sampleCount"])
    if not evidence["runs"]:
        raise Refusal("the_evidence_names_no_runs",
                      "a baseline with no runs behind it is an assertion")
    for k in ("cpuLimit", "memoryLimit", "imageDigest"):
        if not str(measured.get(k) or "").strip():
            raise Refusal("the_measured_under_configuration_is_incomplete",
                          "measuredUnder.%s is empty, and an empty value "
                          "cannot be compared to anything" % k)


    # The registered hashes. Equality, not presence.
    want = registered["registration"]["content_sha256"]
    for field in ("selectionRuleSha256",):
        if evidence[field] != want:
            raise Refusal(
                "the_selection_rule_hash_does_not_match_the_registered_record",
                "evidence.%s is %r but records.json registers %r, so this "
                "baseline was selected under a different rule than the one in "
                "force" % (field, evidence[field], want))
    if measured["referenceLoadSha256"] != want:
        raise Refusal(
            "the_reference_load_hash_does_not_match_the_registered_record",
            "measuredUnder.referenceLoadSha256 is %r but records.json "
            "registers %r" % (measured["referenceLoadSha256"], want))
    band = registered["steady_state_selection"]["gate"]["band"]
    # The band is PER RUNTIME, and the runtime is derived from the runs' own
    # records rather than taken from the baseline's word for itself -- a
    # claimed runtime would let a run be judged by another runtime's band,
    # which is the one thing four separate baselines exist to prevent.
    band_for_runtime = None
    baseline_runtime = None
    checks.append(("ok", "both registered hashes equal records.json's "
                         "content_sha256"))

    # The registered condition set, compared rather than rendered. It was read
    # only by the document generator before, so a baseline measured at another
    # limit passed while contradicting the reference load it claimed.
    cond = registered["reference_load"]["condition_set"]
    fraction = (registered["steady_state_selection"]["rule"]["fraction"])
    for claim_key, cond_key in (("cpuLimit", "cpu_limit"),
                                ("memoryLimit", "memory_limit")):
        if str(measured[claim_key]) != str(cond[cond_key]):
            raise Refusal(
                "the_measured_under_configuration_is_not_the_ratified_one",
                "measuredUnder.%s is %r and the ratified condition set says "
                "%s %r. A baseline measured under other conditions is not a "
                "baseline at this reference load"
                % (claim_key, measured[claim_key], cond_key, cond[cond_key]))
    checks.append(("ok", "cpu and memory limits equal the ratified condition "
                         "set"))

    # The monitoring configuration, checked against what the binary exports.
    if exported is None:
        exported = exported_boundaries()
    want_b = boundaries_sha256(exported)
    if measured["histogramBucketsSha256"] != want_b:
        raise Refusal(
            "the_recorded_histogram_boundaries_are_not_the_exported_ones",
            "the baseline was measured under boundaries hashing to %r and the "
            "binary exports %r. A baseline does not survive a resolution "
            "change in EITHER direction: this is refused whether the recorded "
            "boundaries are older or newer than the running ones"
            % (measured["histogramBucketsSha256"], want_b))
    checks.append(("ok", "recorded histogram boundaries equal the exported "
                         "ones (%s)" % want_b[:12]))

    # The tuning-run bar.
    barred = set(registered["steady_state_selection"]["tuning_run_bar"]
                 ["barred_run_ids"])
    runs = evidence["runs"]
    if not isinstance(runs, list) or not runs:
        raise Refusal("the_evidence_names_no_runs",
                      "a valid baseline must name the runs it was derived from")
    for run_id in runs:
        if run_id in barred:
            raise Refusal(
                "the_evidence_names_a_barred_tuning_run",
                "run %r was used to fit the steadiness band and is "
                "permanently barred from contributing to any published "
                "baseline. A band fitted on a run that also feeds a baseline "
                "is circular" % run_id)

    # The records themselves: resolution, then recomputation.
    ratified = registered["reference_load"]["value_per_pod_requests_per_second"]
    if base.get("recordedAtPerPodRate") != ratified:
        raise Refusal(
            "the_baseline_rate_is_not_the_ratified_reference_load",
            "recordedAtPerPodRate is %r and the registered reference load is "
            "%r" % (base.get("recordedAtPerPodRate"), ratified))
    if measured["perPodRate"] != ratified:
        raise Refusal(
            "the_measured_under_rate_is_not_the_ratified_reference_load",
            "measuredUnder.perPodRate is %r and the registered reference load "
            "is %r" % (measured["perPodRate"], ratified))

    total = 0
    for run_id in runs:
        rec = _run_record(run_id)
        if rec.get("offered_rate") != ratified:
            raise Refusal(
                "a_named_run_was_not_taken_at_the_ratified_reference_load",
                "run %r records offered_rate %r against the ratified %r. The "
                "rate has to agree in three places -- the run, the baseline "
                "and the registered record -- and one of them being copied "
                "from another is exactly what this checks"
                % (run_id, rec.get("offered_rate"), ratified))
        if rec.get("mode") != "bootstrap":
            raise Refusal(
                "a_named_run_is_not_a_bootstrap_run",
                "run %r records mode %r. A baseline comes from bootstrap "
                "runs" % (run_id, rec.get("mode")))
        if str(rec.get("cpu_limit")) != str(measured["cpuLimit"]):
            raise Refusal(
                "a_named_run_was_taken_under_a_different_cpu_limit",
                "run %r records cpu_limit %r and the baseline claims %r"
                % (run_id, rec.get("cpu_limit"), measured["cpuLimit"]))
        # The image digest is compared, or the absence is refused -- never
        # skipped while the report still says it agreed. A comparison that
        # silently no-ops and then publishes a positive verdict is worse than
        # no comparison, because a reader cannot tell the two apart.
        digest = rec.get("image_digest")
        if not digest:
            raise Refusal(
                "a_named_run_records_no_image_digest",
                "run %r records no image_digest, so the baseline's claimed "
                "image %r cannot be checked against it. The check is refused "
                "rather than skipped: reporting that the digest agreed when "
                "no comparison happened is the failure this refuses"
                % (run_id, measured["imageDigest"]))
        if digest != measured["imageDigest"]:
            raise Refusal(
                "a_named_run_was_taken_on_a_different_image",
                "run %r records image digest %r and the baseline claims %r"
                % (run_id, digest, measured["imageDigest"]))
        # The count the REGISTERED RULE selects, not the run's total.
        total += _selected_count(run_id, fraction)
        runtime = run_runtime(run_id)
        if baseline_runtime is None:
            baseline_runtime = runtime
        elif runtime != baseline_runtime:
            raise Refusal(
                "the_named_runs_are_not_all_one_runtime",
                "run %r is a %s run and an earlier named run is a %s run. A "
                "baseline pools two runs of ONE runtime; pooling across "
                "runtimes is the inference between runtimes this story "
                "forbids" % (run_id, runtime, baseline_runtime))
        if band.get("resolved"):
            per_runtime = band.get("fitted_values_per_runtime") or {}
            if runtime not in per_runtime:
                raise Refusal(
                    "no_band_is_registered_for_this_runtime",
                    "the band is resolved but carries no value for runtime "
                    "%r, so this runtime's baseline cannot be judged. A band "
                    "fitted for another runtime is NOT a substitute: that is "
                    "the inference between runtimes this story forbids"
                    % runtime)
            band_for_runtime = per_runtime[runtime]
            range_for_runtime = (band.get("fitted_range_bounds_per_runtime")
                                 or {}).get(runtime)
            verdict = steadiness(_comparable_series(run_id), band_for_runtime,
                                 range_for_runtime)
            if not verdict["passes"]:
                raise Refusal(
                    "a_named_run_is_not_steady_over_the_selected_window",
                    "run %r: %s. The window is NOT re-selected -- this run "
                    "needs re-running" % (run_id, verdict["why"]))
    checks.append(("ok", "%d run record(s) resolved; rate, mode, cpu limit "
                         "and image digest each compared and agreeing"
                         % len(runs)))

    stated = evidence["sampleCount"]
    if stated != total:
        raise Refusal(
            "the_stated_sample_count_does_not_recompute",
            "evidence.sampleCount is %r and the last %g of each named run's "
            "comparable samples -- the window the registered rule selects -- "
            "recomputes to %r. The count is recomputed rather than trusted, "
            "and it is the SELECTED window's count, not the run's total"
            % (stated, fraction, total))
    checks.append(("ok", "sample count recomputes to %d over the selected "
                         "window" % total))

    # The gate, decided against the REGISTERED BAND and -- when that band has
    # a value -- RECOMPUTED from each run's own series.
    #
    # This was the review's most serious finding and it was correct: the first
    # implementation compared the baseline's own steadinessState string to
    # "PASS" and read the band nowhere, so the only thing stopping a baseline
    # from passing the gate was nobody having typed PASS. That is the same
    # bare-assertion hole as the old p95LatencyMsValid boolean, moved one field
    # down -- and it defeated this story's own acceptance criterion.
    unresolved_state = (registered["steady_state_selection"]["gate"]
                        ["state_while_unresolved"])
    state = evidence["steadinessState"]
    if not band.get("resolved"):
        # No value, so the gate cannot be satisfied by anyone, whatever they
        # wrote in the file. Refused even when the claim says PASS -- ESPECIALLY
        # then, because that is the claim that would otherwise slip through.
        raise Refusal(
            "the_steadiness_band_is_provisional",
            "the registered steadiness band carries no value, so the gate is "
            "%s and no baseline can satisfy it. This baseline claims %r. The "
            "band resolves only from a declared tuning run, barred from every "
            "published baseline (Story 10.4)"
            % (unresolved_state, state))
    if state != "PASS":
        raise Refusal(
            "the_steadiness_gate_did_not_pass",
            "evidence.steadinessState is %r. A baseline may declare itself "
            "valid only when the window the rule selected was measured steady"
            % state)
    checks.append(("ok", "the steadiness gate passed against runtime %r's own "
                         "registered band (%.6g)"
                         % (baseline_runtime, band_for_runtime)))
    return checks


# ---------------------------------------------------------------------------
# The document. Generated from the artifact -- never edited.
# ---------------------------------------------------------------------------

def render(registered):
    rl = registered["reference_load"]
    ss = registered["steady_state_selection"]
    rule, gate, bar = ss["rule"], ss["gate"], ss["tuning_run_bar"]
    band = gate["band"]
    reg = registered["registration"]
    out = []
    w = out.append

    w("# Calibration records")
    w("")
    w("**Generated from `records.json` by `records.py`. Do not edit this file** "
      "-- regenerate it, or `check-calibration` fails.")
    w("")
    w("Two declarations, registered under **one** content hash: the reference "
      "load every calibration measurement is taken at, and the rule that "
      "decides which samples a baseline is computed from. They register "
      "together because neither means anything alone.")
    w("")
    w("    content_sha256: %s" % reg["content_sha256"])
    w("")
    w("Fixed before %s" % reg["fixed_before"])
    w("")

    w("## The reference load")
    w("")
    w("**%s req/s per pod**, ratified by the %s on %s."
      % (rl["value_per_pod_requests_per_second"], rl["ratified_by"],
         rl["ratified_on"]))
    w("")
    w("%s." % sentence(rl["what_it_is"]))
    w("")
    w("### The condition set it is measured under")
    w("")
    w("| Condition | Value |")
    w("|-----------|-------|")
    for k, v in sorted(rl["condition_set"].items()):
        w("| `%s` | %s |" % (k, v))
    w("")
    w("### The four binding conditions")
    w("")
    w("These are **binding acceptance requirements, not advice**. A "
      "measurement that does not carry them is not a measurement of this "
      "reference load, and a story that reports a baseline without them is "
      "incomplete regardless of what it measured.")
    w("")
    for i, c in enumerate(rl["binding_conditions"], 1):
        w("%d. **`%s`** -- %s." % (i, c["id"], c["requirement"]))
        w("   *Why:* %s." % c["why"])
        w("")
    w("> The ~875 req/s per-pod knee is an **estimate**, not a measurement: %s."
      % _condition(rl, "estimated_knee_stays_provisional")["why"])
    w("")

    w("## The steady-state selection rule")
    w("")
    w("**%s** (`%s`, fraction %s)."
      % (sentence(rule["statement"]), rule["id"], rule["fraction"]))
    w("")
    w("*Comparable:* %s." % rule["comparable"])
    w("")
    w("*Registered as-is because:* %s." % rule["registered_as_is_because"])
    w("")
    w("*Its own weakness:* %s." % rule["its_own_weakness"])
    w("")

    w("## The gate on it")
    w("")
    w("`%s` gates **%s**." % (gate["id"], gate["gates"]))
    w("")
    w("%s." % sentence(gate["what_it_checks"]))
    w("")
    w("**The gate cannot move the window.** %s" % gate["never_selects"]
      .split("THE GATE CANNOT MOVE THE WINDOW. ")[1])
    w("")
    w("*A failure is a refusal, not a correction:* %s."
      % gate["failure_is_a_refusal_not_a_correction"])
    w("")
    w("*Evaluated per run:* %s." % gate["evaluated_per_run"])
    w("")
    w("### The band is PROVISIONAL")
    w("")
    w("| Field | Value |")
    w("|-------|-------|")
    w("| resolved | **%s** |" % band["resolved"])
    w("| value | %s |" % ("none" if band["value"] is None
                          else band["value"]))
    w("| state while unresolved | **%s** |" % gate["state_while_unresolved"])
    w("")
    w("*Awaits:* %s." % band["awaits"])
    w("")
    w("*Why it cannot be fitted from the retained runs:* %s."
      % band["why_it_cannot_be_fitted_from_the_retained_runs"])
    w("")
    w("*How it resolves:* %s." % band["how_it_resolves"])
    w("")
    w("**Consequence, published rather than engineered around.** %s"
      % gate["undecidable_never_passes"])
    w("")

    # The fitting procedure, published because a procedure nobody can read is
    # not a procedure anyone can check.
    proc = gate["band_fitting_procedure"]
    pr = proc["per_runtime_not_shared"]
    mg = proc["margin"]
    w("### How the band is fitted")
    w("")
    w("Declared before %s" % proc["declared_before"] + ".")
    w("")
    w("| | |")
    w("| --- | --- |")
    w("| statistic | `%s` |" % proc["statistic"])
    w("| measured over | %s |" % proc["measured_over"])
    w("| margin | %s |" % ("**provisional -- no value**"
                           if mg["value"] is None else mg["value"]))
    w("| tuning runs per runtime | %s |" % proc["tuning_runs_per_runtime"])
    w("| scope | %s |" % pr["default"])
    w("")
    w("*Why the maximum and not a percentile:* %s."
      % proc["why_the_maximum_and_not_a_percentile"])
    w("")
    w("*Why a margin is needed:* %s." % mg["why_a_margin_is_needed"])
    w("")
    w("*Ratified:* %s." % mg["ratified"])
    w("")
    w("*Why it is a researcher decision and not a derived one:* %s."
      % mg["why_it_is_a_researcher_decision"])
    w("")
    w("*Why two tuning runs per runtime:* %s." % proc["why_two_runs"])
    w("")
    w("*Combined across the two runs:* %s." % proc["combined_across_runs"])
    w("")
    w("**Per runtime, not shared.** %s" % pr["why"] + ".")
    w("")
    w("*A shared band is not forbidden:* %s."
      % pr["a_shared_band_requires_justification"])
    w("")
    w("*What would justify one:* %s." % pr["what_would_justify_one"])
    w("")
    w("### Amendments to the criterion")
    w("")
    for a in gate["criterion_amendments"]:
        w("**%s.** %s." % (a["date"], sentence(a["amendment"])))
        w("")
        w("*Why:* %s." % a["why"])
        w("")
        w("*Why not a separate drift bound:* %s."
          % a["why_not_a_separate_drift_bound"])
        w("")
        w("*Ordered before:* %s." % a["ordered_before"])
        w("")
        w("*Runs retained:* %s." % a["runs_retained"])
        w("")
    osens = gate["outlier_sensitivity_of_the_maximum"]
    w("### Outlier sensitivity of the maximum")
    w("")
    w("*The concern:* %s." % osens["concern"])
    w("")
    w("*Measured before registering:* %s." % osens["measured_before_registering"])
    w("")
    w("*What the tuning runs showed:* %s." % osens["what_the_tuning_runs_showed"])
    w("")
    w("### The anti-retrofit guard")
    w("")
    w(sentence(band["must_recompute_from_its_tuning_runs"]) + ".")
    w("")
    if band.get("resolved"):
        w("| runtime | step band | range bound | fitted from |")
        w("| --- | --- | --- | --- |")
        per = band.get("fitted_values_per_runtime") or {}
        rng = band.get("fitted_range_bounds_per_runtime") or {}
        for rt in sorted(per):
            w("| %s | %s | %s | %s |"
              % (rt, per[rt], rng.get(rt, "none"),
                 ", ".join("`%s`" % r for r in
                           (band.get("fit_detail", {}).get(rt, {})
                            .get("runs") or band.get("fitted_from", [])))))
    else:
        w("No band is fitted, so there is nothing to recompute. "
          "`fitted_from` is empty, every per-runtime figure is absent, and "
          "the gate refuses every validity claim.")
    w("")

    w("## The tuning-run bar")
    w("")
    w("%s" % sentence(bar["rule"]) + ".")
    w("")
    w("Declared before any measurement: **%s**. Barred run ids: **%s**."
      % (bar["declared_before_any_measurement"],
         ", ".join("`%s`" % r for r in bar["barred_run_ids"])
         if bar["barred_run_ids"] else "none yet"))
    w("")
    w("*Why the list is empty:* %s." % bar["why_the_list_is_empty"])
    w("")

    w("## What a baseline must carry to declare itself valid")
    w("")
    w("Presence earns nothing. Every claim below is checked by **resolving a "
      "record or recomputing a figure** against the calibration records the "
      "baseline names, which is why a complete-looking block is not enough.")
    w("")
    w("| Half | Field | Verified by |")
    w("|------|-------|-------------|")
    for f in REQUIRED_EVIDENCE:
        how = {
            "runs": "each id resolves to a run directory and a `run.json`",
            "sampleCount": "recomputed from the named runs' own sample series",
            "selectionRuleSha256": "equals this artifact's `content_sha256`",
            "steadinessState": "must be `PASS`; `UNDECIDABLE` never passes",
        }[f]
        w("| evidence | `%s` | %s |" % (f, how))
    for f in REQUIRED_MEASURED_UNDER:
        how = {
            "histogramBucketsSha256": "equals the boundaries the binary "
                                      "exports, refused in either direction",
            "cpuLimit": "equals each named run's own recorded `cpu_limit`",
            "memoryLimit": "declared beside the rest of the condition set",
            "perPodRate": "equals the ratified reference load AND each named "
                          "run's own `offered_rate`",
            "imageDigest": "equals each named run's recorded `image_digest`",
            "referenceLoadSha256": "equals this artifact's `content_sha256`",
        }[f]
        w("| measuredUnder | `%s` | %s |" % (f, how))
    w("")
    w("## The monitoring configuration a baseline binds to")
    w("")
    mc = registered["monitoring_configuration"]
    w("| Field | Value |")
    w("|-------|-------|")
    w("| boundaries | `%s` |" % mc["histogram_boundaries_canonical"])
    w("| sha256 | `%s` |" % mc["histogram_boundaries_sha256"])
    w("| read from | `%s` |" % mc["read_from"])
    w("")
    w("*Why recorded here:* %s." % mc["why_recorded_here"])
    w("")
    w("The histogram boundaries are canonicalised as **whole microseconds, "
      "ascending, comma-joined** before hashing. Integers deliberately: Go's "
      "`'f'` verb and Python's `repr` disagree on the shortest round-tripping "
      "form of `5e-05`, which is the first boundary here, and a hash that "
      "depends on which language rendered it is not a hash of the "
      "configuration. A boundary that is not a whole number of microseconds is "
      "refused rather than rounded.")
    w("")
    return "\n".join(out) + "\n"


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------

def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--write", action="store_true",
                    help="regenerate records.json and RECORDS.md")
    ap.add_argument("--fit-band", metavar="RUN_ID",
                    help="apply the declared fitting procedure to one tuning "
                         "run and report the band it yields. Reports only: "
                         "it writes nothing, because a band reaches the "
                         "record through --write with the run named in "
                         "`fitted_from`, where the guard recomputes it.")
    ap.add_argument("--diagnose", metavar="RUN_ID", nargs="?", const="ALL",
                    help="report drift and outlier-sensitivity diagnostics "
                         "over one run's selected window, or over every "
                         "tuning run with no argument. Diagnostics only: "
                         "nothing here gates or selects anything.")
    ap.add_argument("--derive-baseline", metavar="RUNTIME",
                    help="derive one runtime's warm baseline from its two "
                         "declared baseline runs and report it.")
    ap.add_argument("--apply", action="store_true",
                    help="with --derive-baseline, write the derived figures "
                         "and the full validity block into the runtime's "
                         "thresholds file.")
    ap.add_argument("--register-band", action="store_true",
                    help="fit every runtime's band from its own declared "
                         "tuning runs, write band.json, and bar those runs "
                         "from every published baseline. Refuses if a band "
                         "is already registered.")
    ap.add_argument("--verify-baseline", metavar="THRESHOLDS",
                    help="verify one threshold file's validity claim against "
                         "the calibration records it names")
    args = ap.parse_args(argv)

    if args.write:
        registered = register(build())
        text = json.dumps(registered, indent=2, sort_keys=True,
                          ensure_ascii=False) + "\n"
        with open(ARTIFACT, "w") as fh:
            fh.write(text)
        with open(DOCUMENT, "w") as fh:
            fh.write(render(registered))
        print("wrote records.json and RECORDS.md (%s)"
              % registered["registration"]["content_sha256"][:12])
        return 0

    if args.derive_baseline:
        with open(ARTIFACT) as fh:
            registered = json.load(fh)
        try:
            d = derive_baseline(registered, args.derive_baseline)
        except Refusal as exc:
            print("REFUSED %s" % exc.key, file=sys.stderr)
            print("        %s" % exc.detail, file=sys.stderr)
            return 1
        print("%s: p95 %.4f ms, servedRatePerCPU %.1f, from %d pooled samples"
              % (d["runtime"], d["p95_latency_ms"], d["served_rate_per_cpu"],
                 d["sample_count"]))
        for r in d["runs"]:
            v = d["gate"][r]
            print("   %-44s gate %s (suffix %s <= %s)"
                  % (r, v["state"], v["steady_suffix_start_index"],
                     v["selected_window_start_index"]))
        if args.apply:
            path = os.path.join(HERE, "thresholds",
                                "%s.yaml" % args.derive_baseline)
            try:
                wrote = apply_baseline(path, d, registered)
            except Refusal as exc:
                print("REFUSED %s" % exc.key, file=sys.stderr)
                print("        %s" % exc.detail, file=sys.stderr)
                return 1
            print("   wrote %s: %s" % (path, ", ".join(wrote)))
        else:
            print()
            print(baseline_yaml(d, registered))
        return 0

    if args.diagnose:
        ids = ([r for rs in discover_tuning_runs().values() for r in rs]
               if args.diagnose == "ALL" else [args.diagnose])
        for run_id in sorted(ids):
            d = window_diagnostics(_comparable_series(run_id))
            print("%s (runtime %s)" % (run_id, run_runtime(run_id)))
            for k in ("selected_window_samples", "step_max",
                      "step_second_max", "step_median",
                      "max_over_second_max", "max_over_median",
                      "band_if_top_transition_dropped",
                      "transitions_above_half_the_max",
                      "window_min", "window_max", "range_relative",
                      "net_drift_relative", "half_to_half_relative",
                      "monotone_fraction"):
                if k in d:
                    v = d[k]
                    print("   %-34s %s" % (k, "n/a" if v is None
                                           else ("%.6g" % v
                                                 if isinstance(v, float)
                                                 else v)))
            print()
        return 0

    if args.register_band:
        with open(ARTIFACT) as fh:
            registered = json.load(fh)
        try:
            fit = register_band(registered)
        except Refusal as exc:
            print("REFUSED %s" % exc.key, file=sys.stderr)
            print("        %s" % exc.detail, file=sys.stderr)
            return 1
        with open(BAND_FIT, "w") as fh:
            fh.write(json.dumps(fit, indent=2, sort_keys=True,
                                ensure_ascii=False) + "\n")
        for runtime, d in sorted(fit["fit_detail"].items()):
            print("%-8s band %.6g  (max %.6g x %s)"
                  % (runtime, d["band"], d["combined_max"], BAND_MARGIN))
            for r, m in sorted(d["observed_maxima"].items()):
                print("           %-44s max %.6g" % (r, m))
            print("           spread between the two runs: %.6g absolute, "
                  "%s relative"
                  % (d["spread_absolute"],
                     "n/a" if d["spread_relative"] is None
                     else "%.3g" % d["spread_relative"]))
        print()
        print("wrote band.json. Run --write to fold it into records.json, "
              "then make verify to recompute it.")
        return 0

    if args.fit_band:
        with open(ARTIFACT) as fh:
            registered = json.load(fh)
        proc = (registered["steady_state_selection"]["gate"]
                ["band_fitting_procedure"])
        try:
            runtime = run_runtime(args.fit_band)
            fit = fit_band(_comparable_series(args.fit_band),
                           proc["margin"]["value"])
        except Refusal as exc:
            print("REFUSED %s" % exc.key, file=sys.stderr)
            print("        %s" % exc.detail, file=sys.stderr)
            return 1
        print("run %s (runtime %s)" % (args.fit_band, runtime))
        for k in ("selected_window_start_index", "selected_window_samples",
                  "transitions_measured", "zero_reference_transitions",
                  "observed_max_relative_change", "margin", "band"):
            print("   %-32s %s" % (k, fit[k]))
        print("   NOTE: reported, not written. The band enters the record "
              "through --write with %r named in fitted_from." % args.fit_band)
        return 0

    if args.verify_baseline:
        try:
            import yaml
        except ImportError:
            # The gate degrades rather than dying, which is the property
            # AGENTS.md records for every one of these recipes.
            print("SKIPPED --verify-baseline: pyyaml not installed")
            return 0
        try:
            with open(ARTIFACT) as fh:
                registered = json.load(fh)
            verify_registration(registered)
            with open(args.verify_baseline) as fh:
                thresholds = yaml.safe_load(fh)
            for level, detail in verify_baseline(thresholds, registered):
                print("   [%-7s] %s" % (level, detail))
        except Refusal as exc:
            print("REFUSED %s" % exc.key, file=sys.stderr)
            print("        %s" % exc.detail, file=sys.stderr)
            return 1
        return 0

    if not os.path.isfile(ARTIFACT):
        print("records.json is absent. Run with --write", file=sys.stderr)
        return 1
    with open(ARTIFACT) as fh:
        registered = json.load(fh)
    try:
        digest = verify_registration(registered)
        # THE ANTI-RETROFIT GUARD, on the default path: every gate run
        # recomputes each registered band from the tuning run it names. A band
        # widened by hand is refused here, whether or not any baseline cites
        # it yet.
        for level, detail in verify_band_provenance(registered):
            print("   [%-7s] %s" % (level, detail))
    except Refusal as exc:
        print("REFUSED %s" % exc.key, file=sys.stderr)
        print("        %s" % exc.detail, file=sys.stderr)
        return 1
    expected = register(build())
    if content_hash(expected) != digest:
        print("REFUSED the_artifact_is_not_what_the_tool_renders",
              file=sys.stderr)
        print("        records.json registers %s and the tool now builds %s. "
              "Regenerate it with --write" % (digest[:12],
                                              content_hash(expected)[:12]),
              file=sys.stderr)
        return 1
    if not os.path.isfile(DOCUMENT):
        print("RECORDS.md is absent. Run with --write", file=sys.stderr)
        return 1
    if open(DOCUMENT).read() != render(registered):
        print("REFUSED the_document_is_not_what_the_tool_renders",
              file=sys.stderr)
        print("        RECORDS.md differs from the render of records.json. "
              "Regenerate it with --write rather than editing it",
              file=sys.stderr)
        return 1
    print("records.json and RECORDS.md are current (%s)" % digest[:12])
    return 0


if __name__ == "__main__":
    sys.exit(main())
