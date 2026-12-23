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


def separation_of_run_classes():
    return {
        "classes": ["tuning-run", "validation-run", "baseline-run"],
        "rule": "MUTUALLY EXCLUSIVE. A run carrying more than one is refused "
                "by both verifiers",
        "instability_cases":
            "carry `instability-case` and are barred from band fitting, from "
            "the validation statistics and from every published baseline "
            "alike",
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
    ]


def campaign_size():
    clean = CLEAN_RUNS_PER_RUNTIME * len(RUNTIMES)
    inst = instability_arm()["runs_per_runtime"] * len(RUNTIMES)
    return {
        "clean_runs": clean,
        "instability_runs": inst,
        "total_runs": clean + inst,
        "minutes_per_run_measured": 7,
        "estimated_hours": round((clean + inst) * 7 / 60.0, 1),
        "sessions":
            "necessarily spread across sessions, which is what the "
            "randomised or interleaved runtime order requires anyway",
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
    w("*Instability cases:* %s.\n" % sep["instability_cases"])

    w("## Post-observation amendments\n")
    w("Every design change made AFTER data was seen, with what was seen. "
      "Part of this design does not predate the evidence, and this register "
      "says which part.\n")
    w("| # | observed | amendment |")
    w("|---|---|---|")
    for a in reg["post_observation_amendments"]:
        w("| %s | %s | %s |" % (a["id"], a["observed"], a["amendment"]))
    w("")

    cs = reg["campaign_size"]
    w("## Size\n")
    w("%d clean + %d instability = **%d runs, about %.1f hours** at a "
      "measured %d minutes per run. %s.\n"
      % (cs["clean_runs"], cs["instability_runs"], cs["total_runs"],
         cs["estimated_hours"], cs["minutes_per_run_measured"],
         records.sentence(cs["sessions"])))
    return "\n".join(out) + "\n"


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
        reg = records.register(build())
        with open(ARTIFACT, "w") as fh:
            fh.write(json.dumps(reg, indent=2, sort_keys=True,
                                ensure_ascii=False) + "\n")
        with open(DOCUMENT, "w") as fh:
            fh.write(render(reg))
        print("wrote validation-plan.json and VALIDATION-PLAN.md (%s)"
              % reg["registration"]["content_sha256"][:12])
        return 0

    reg = committed()
    rebuilt = records.register(build())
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
