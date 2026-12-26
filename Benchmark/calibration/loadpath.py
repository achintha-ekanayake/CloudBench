#!/usr/bin/env python3
"""Story 10.6's five declarations: the load path's sustained-rate sweep,
fixed before any rate is offered.

WHY A DECLARATION AND NOT A MEASUREMENT
---------------------------------------
Story 10.3's ratified reference load carries four binding conditions, and
`harness_saturation_ruled_out` is one of them. A binding condition is a
condition of *acceptance*: a baseline that ignores one is INCOMPLETE, not
merely unusual. Nothing in this repository measures the load path's own
ceiling, so that condition is unmet by evidence for every figure the epic has
published, and this story is what makes it meetable.

The sweep itself CANNOT START: its cost is the number of rates times the
per-rate duration times the repeat count, and the experimental budget for
that is the researcher's to set. What CAN ship -- and what ships here -- is
every rule the sweep will be judged by, fixed before the data exists, so the
sweep is graded rather than described. Two of the five declarations therefore
resolve today and three carry no value: a rule awaiting a budget names the
decision it awaits and refuses to stand in for it.

WHAT IS SOUGHT, AND WHAT WOULD NOT ANSWER IT
--------------------------------------------
The highest offered rate at which SERVED SHARE remains exactly 1.0000 --
not the highest rate at which it is close to one. Any unserved request is
unmet demand, and the figure's whole purpose is the rate below which there is
none. A tolerance would make the ceiling a function of the tolerance.

The path is ALL FOUR SERVICES. A per-service figure answers a different
question, because the ceiling is set by whichever hop binds first and which
hop that is cannot be known in advance.

Connection lifetime is a NAMED CONDITION of the measurement, not a variable:
a later configuration change invalidates the figure rather than scaling it.

WHAT THIS MODULE DOES NOT DO
----------------------------
It records nothing and judges nothing. Following Story 10.4b's split, the
sweep driver will record and judge nothing while the analyser judges and
touches no cluster -- which is what let 10.4b's outcome be recomputed after
the fact. This module is neither: it is the declaration both of them are
graded against.

It also registers NO new scientific threshold. The rate ladder is DERIVED
from the already-ratified reference load rather than invented beside it, and
every quantity that would be a new threshold -- the ladder's extent, the
per-rate duration, the repeat count -- is provisional and names the budget
decision it awaits.
"""

import argparse
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import records  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
ARTIFACT = os.path.join(HERE, "loadpath.json")
DOCUMENT = os.path.join(HERE, "LOADPATH.md")


class Refusal(Exception):
    def __init__(self, key, detail=""):
        super().__init__("%s: %s" % (key, detail) if detail else key)
        self.key = key
        self.detail = detail


REFUSAL_KEYS = (
    "a_budget_has_not_been_set",
    "a_ceiling_was_asked_for_from_an_empty_sweep",
    "a_co_tenant_was_present_at_this_rate",
    "a_rate_carries_no_isolation_evidence",
    "a_rate_carries_no_positive_evidence",
    "a_restart_occurred_on_the_request_path",
    "a_served_share_is_not_a_share",
    "an_autoscaler_owned_marker_is_set",
    "an_existing_hpa_was_found",
    "a_provisional_quantity_has_no_value",
    "the_served_share_rule_admits_no_tolerance",
    "the_asynchronous_consumer_fell_behind",
)


# --- what served share is, exactly -----------------------------------------

# EXACT. Not 0.999, not "within one request". Declared as a constant so the
# one place a tolerance could be introduced is visible, and so a test can
# assert that no tolerance exists rather than hoping none was added.
SERVED_SHARE_FOR_A_SUSTAINED_RATE = 1.0

# The services the figure is about, named because "the load path" is
# otherwise whatever the person running the sweep had deployed.
#
# CORRECTED 2026-12-27. The first version of this file named `gateway`,
# `catalog`, `pricing` and `inventory`. Three of those four do not exist in
# this benchmark. The real services are below, and the error mattered more
# than a misspelling would: a declaration whose whole job is to pin what gets
# measured had pinned services nothing would measure.
#
# THE SPLIT IS THE POINT. `orders` is NOT on the synchronous request path.
# `checkout` publishes an order-placed event to a durable subject and
# `orders` consumes it in queue-group mode (AD-9, AD-19), so a request
# returns once the event is PUBLISHED, not once the order is processed.
# Served share therefore cannot speak for `orders` at all: the synchronous
# path can serve every request while orders falls permanently behind, and a
# sweep that measured served share alone would call that rate sustained.
SYNCHRONOUS_REQUEST_PATH = ("frontend", "catalog", "checkout")
ASYNCHRONOUS_CONSUMERS = ("orders",)
THE_SERVICES = SYNCHRONOUS_REQUEST_PATH + ASYNCHRONOUS_CONSUMERS


def served_share(offered, served):
    """The fraction of offered requests the path actually served.

    Refuses rather than clamping: a share above one means more responses than
    requests, which is a counting defect in the harness and not a ceiling, and
    silently clamping it to 1.0 would publish a sustained rate on the strength
    of a miscount.
    """
    if offered <= 0:
        raise Refusal("a_served_share_is_not_a_share",
                      "%r offered request(s) is not a denominator" % offered)
    if served < 0 or served > offered:
        raise Refusal(
            "a_served_share_is_not_a_share",
            "%r served of %r offered is outside [0, 1]. More served than "
            "offered is a counting defect in the harness, not a ceiling"
            % (served, offered))
    return served / offered


# What a sustained rate requires of the ASYNCHRONOUS half. Served share is
# silent about it, so a second condition is declared rather than assumed:
# the consumer's backlog at the end of the rate's window must be no larger
# than at the start. A backlog that grows is unprocessed demand, which is the
# same thing an unserved request is -- just deferred, and invisible to the
# generator.
#
# EQUALITY IS ADMITTED and growth is not. A steady non-zero backlog is a
# consumer keeping pace with a queue it never empties, which is sustainable;
# a growing one is not, however small the growth, because the figure sought
# is the rate below which there is no unmet demand.
BACKLOG_MUST_NOT_GROW = True


def async_backlog_is_bounded(start_backlog, end_backlog):
    """Whether the asynchronous consumer kept pace across the window.

    Refuses an absent reading rather than treating it as zero: a rate with no
    backlog observation has not been shown to have drained, and this story's
    acceptance says a row with no positive evidence is UNPROVEN.
    """
    for name, value in (("start", start_backlog), ("end", end_backlog)):
        if value is None:
            raise Refusal(
                "a_rate_carries_no_positive_evidence",
                "the rate carries no %s-of-window backlog reading for the "
                "asynchronous consumer. Served share is silent about "
                "`orders`, so an absent backlog reading leaves the "
                "asynchronous half unmeasured rather than fine" % name)
        if value < 0:
            raise Refusal("a_served_share_is_not_a_share",
                          "a backlog of %r is not a count" % value)
    return end_backlog <= start_backlog


def rate_is_sustained(offered, served, tolerance=None):
    """Whether this rate counts as sustained. Exact, by declaration.

    `tolerance` exists only to be refused. A later caller who finds a rate
    failing by one request in a million will reach for one, and the rule
    would then be a description of what the first sweep happened to do. The
    parameter makes that reach fail loudly at the call site instead of
    quietly succeeding somewhere else, and keeps the reason attached to it:
    a tolerance makes the ceiling a function of the tolerance.
    """
    if tolerance is not None:
        raise Refusal(
            "the_served_share_rule_admits_no_tolerance",
            "a tolerance of %r was offered. Served share for a sustained "
            "rate is exactly %s: any unserved request is unmet demand, and "
            "the figure's purpose is the rate below which there is none. A "
            "tolerance would make the ceiling a function of the tolerance "
            "rather than of the path"
            % (tolerance, "%.4f" % SERVED_SHARE_FOR_A_SUSTAINED_RATE))
    return served_share(offered, served) == SERVED_SHARE_FOR_A_SUSTAINED_RATE


# --- declaration 1: the sweep schedule -------------------------------------

# WALKED, not bisected, and the reason is the assumption each makes.
# Bisection assumes served share is MONOTONE in offered rate -- that once it
# falls it stays fallen -- and that assumption is exactly what a saturating
# path can violate: a rate above a transient bottleneck can serve fully while
# a lower one did not. Walking assumes nothing and costs more, and the extra
# cost is the price of not assuming the answer.
SWEEP_IS_WALKED = True
MONOTONICITY_IS_ASSUMED = False

# The ladder is DERIVED from the ratified reference load, in multiples of it,
# so the sweep is anchored to the load the baselines were taken at rather
# than to a number invented here. A multiplier below one is included because
# the question "does the path sustain the reference load" has a NO answer
# that must be measurable: a ladder starting at the reference load could only
# ever confirm it.
LADDER_MULTIPLIERS_OF_THE_REFERENCE_LOAD = (0.25, 0.5, 0.75, 1.0, 1.5, 2.0)


def rate_ladder(pods=1):
    """The offered rates, derived from the registered reference load.

    `pods` scales it because the reference load is PER POD and the path's
    ceiling is an aggregate. The multiplication is here rather than in the
    caller so a sweep cannot quietly offer a per-pod rate to a multi-pod
    deployment and record it as the aggregate.
    """
    if pods < 1:
        raise Refusal("a_served_share_is_not_a_share",
                      "%r pod(s) is not a deployment" % pods)
    per_pod = records.reference_load()["value_per_pod_requests_per_second"]
    return tuple(m * per_pod * pods
                 for m in LADDER_MULTIPLIERS_OF_THE_REFERENCE_LOAD)


# --- declaration 2: duration and repeats (PROVISIONAL) ---------------------

# These are the budget. Each carries no value and names the decision it
# awaits, exactly as `criteria.py`'s provisional thresholds do. A tool that
# substituted a default here would have set the experimental budget by
# omission, which is the one thing this story's own "What blocks it" section
# says it may not do.
PROVISIONAL = {
    "per_rate_duration_seconds": {
        "awaits": "the experimental budget for the sweep",
        "why_it_cannot_be_defaulted":
            "the duration must be long enough for the steady-state selection "
            "rule to select a window at all, and the rule selects the last "
            "40% of a run's comparable samples. Too short a run selects too "
            "few samples to judge; too long a one multiplies the whole "
            "sweep. Which trade is acceptable is a budget decision",
        "constraint_it_must_satisfy":
            "the selected window must hold at least two comparable samples, "
            "below which `records.py`'s own gate is UNDECIDABLE rather than "
            "steady -- so a duration is not merely small, it is unjudgeable",
    },
    "repeats_per_rate": {
        "awaits": "the experimental budget for the sweep",
        "why_it_cannot_be_defaulted":
            "one repeat cannot distinguish a ceiling from a bad run, and the "
            "number needed depends on how often a rate is expected to refuse "
            "for an environmental reason. This epic's instability ladder "
            "needed 29 clean runs per runtime for a one-sided exact bound; "
            "whether this sweep needs a bound at all, or only a repeated "
            "observation, is a design decision with a cost attached",
    },
    "ladder_extent_above_the_reference_load": {
        "awaits": "the experimental budget for the sweep",
        "why_it_cannot_be_defaulted":
            "the multipliers above stop at 2.0, which is enough to show "
            "whether the reference load has headroom but not where the "
            "ceiling is if it lies higher. Extending the ladder is pure "
            "added cost and buys a figure the epic may not need",
    },
}


def provisional(name):
    """A provisional quantity, which carries no value and says what it awaits.

    Raises on any attempt to read a value, because the hole this closes is a
    caller that reads a missing threshold as zero or as a default.
    """
    if name not in PROVISIONAL:
        raise Refusal("a_provisional_quantity_has_no_value",
                      "%r is not a declared provisional quantity" % (name,))
    block = dict(PROVISIONAL[name])
    block["name"] = name
    block["has_a_value"] = False
    return block


def budget_is_set():
    """No. Published as a function so the sweep driver asks rather than
    assumes, and so the answer moves when the budget is registered."""
    return False


def require_budget():
    if not budget_is_set():
        raise Refusal(
            "a_budget_has_not_been_set",
            "the sweep's cost is the number of rates times the per-rate "
            "duration times the repeat count, and %d of those are "
            "provisional: %s. The declarations ship and are graded without a "
            "budget; the sweep does not start without one"
            % (len(PROVISIONAL), ", ".join(sorted(PROVISIONAL))))


# --- declaration 3: the refusals -------------------------------------------

# Each REFUSES THE RATE rather than annotating it. Story 10.4b's campaign is
# the argument: a masked failure reads as a measurement, and a rate carrying
# a note nobody reads is a rate that will be quoted.
RATE_REFUSALS = {
    "a_restart_occurred_on_the_request_path": {
        "what": "any container on any of the four services restarted during "
                "the rate's window",
        "why": "a restart drops in-flight requests, so served share below "
               "one measures the restart and not the ceiling -- and a "
               "restart that happened to fall between requests makes a "
               "share of exactly one meaningless too",
    },
    "an_autoscaler_owned_marker_is_set": {
        "what": "the autoscaler-owned marker is set on the deployment",
        "why": "the replica count is then not the one the sweep believes it "
               "is offering load to, so the per-pod rate is unknown",
    },
    "an_existing_hpa_was_found": {
        "what": "an HPA exists against any of the four services",
        "why": "the replica count can change mid-rate, which changes the "
               "aggregate the rate was derived from while it is being "
               "offered",
    },
    "the_asynchronous_consumer_fell_behind": {
        "what": "the asynchronous consumer's backlog was larger at the end "
                "of the rate's window than at its start",
        "why": "`orders` consumes order-placed events from a durable "
               "subject, so a request returns once the event is published "
               "and served share is silent about whether the order was ever "
               "processed. The synchronous path can serve every request "
               "while the consumer falls permanently behind, and a growing "
               "backlog is unmet demand the generator cannot see",
    },
    "a_co_tenant_was_present_at_this_rate": {
        "what": "another cluster or workload was running on the host during "
                "this rate's window",
        "why": "a co-tenant competes for the same CPU and the same port "
               "range, so a ceiling measured beside one is the host's "
               "ceiling under competition and not the path's",
    },
}


def check_rate_admissible(evidence):
    """Refuse a rate on the first condition it fails. One rate, one verdict.

    `evidence` carries the positive observations the rate must come with.
    An ABSENT observation refuses as loudly as a bad one: a rate with no
    isolation evidence is UNPROVEN, and this story's acceptance says an
    unproven row is not a pass.
    """
    if evidence.get("restarts_on_the_request_path") is None:
        raise Refusal(
            "a_rate_carries_no_positive_evidence",
            "the rate carries no restart observation at all. Absent evidence "
            "is not evidence of absence, and a missing count must refuse "
            "rather than read as zero")
    if evidence["restarts_on_the_request_path"] > 0:
        raise Refusal("a_restart_occurred_on_the_request_path",
                      "%d restart(s) during this rate's window"
                      % evidence["restarts_on_the_request_path"])
    if evidence.get("autoscaler_owned_marker_set") is None:
        raise Refusal("a_rate_carries_no_positive_evidence",
                      "the rate carries no marker observation")
    if evidence["autoscaler_owned_marker_set"]:
        raise Refusal("an_autoscaler_owned_marker_is_set",
                      "the marker is set, so the replica count is not the "
                      "one this rate was derived from")
    if evidence.get("hpas_found") is None:
        raise Refusal("a_rate_carries_no_positive_evidence",
                      "the rate carries no HPA observation")
    if evidence["hpas_found"]:
        raise Refusal("an_existing_hpa_was_found",
                      "HPA(s) %r present" % (evidence["hpas_found"],))
    iso = evidence.get("isolation")
    if iso is None:
        raise Refusal(
            "a_rate_carries_no_isolation_evidence",
            "this rate carries no isolation record. The researcher recorded "
            "host isolation as a prerequisite for authoritative calibration "
            "measurements, and a once-at-the-start check is not evidence "
            "about a later rate -- on 2026-12-26 a start-of-day verification "
            "was false by 08:40Z")
    if iso.get("co_tenants"):
        raise Refusal("a_co_tenant_was_present_at_this_rate",
                      "co-tenant(s) %r during this rate's window"
                      % (iso["co_tenants"],))
    # The asynchronous half, which served share cannot see.
    if not async_backlog_is_bounded(evidence.get("backlog_at_window_start"),
                                    evidence.get("backlog_at_window_end")):
        raise Refusal(
            "the_asynchronous_consumer_fell_behind",
            "the consumer backlog grew from %r to %r across this rate's "
            "window. The synchronous path may have served every request "
            "while `orders` fell permanently behind, and a growing backlog "
            "is unmet demand that the generator cannot see"
            % (evidence.get("backlog_at_window_start"),
               evidence.get("backlog_at_window_end")))
    return True


# --- declaration 4: the non-monotonicity rule ------------------------------

# THE CEILING IS THE LOWEST RATE AT WHICH SERVED SHARE FELL. Declared before
# any data exists, which is the point: after seeing a recovery the tempting
# reading is that the fall was noise and the higher rate is the real ceiling,
# and that reading cannot be distinguished from wishful thinking once the
# data is in front of you.
#
# The recovery is PUBLISHED BESIDE IT rather than dropped, because a path
# that fails at 150 and succeeds at 200 has told you something real about
# itself that a single number cannot carry.
CEILING_IS_THE_LOWEST_FAILING_RATE = True


def sustained_ceiling(rows):
    """The sustained rate, and every recovery above it.

    `rows` are per-rate outcomes in any order, each with `rate` and
    `sustained`. Returns the highest rate below the LOWEST failing rate --
    not the highest sustained rate, which is the reading a recovery would
    corrupt.
    """
    if not rows:
        raise Refusal(
            "a_ceiling_was_asked_for_from_an_empty_sweep",
            "no rate was offered, so there is no ceiling. A sweep with no "
            "rows is not a sweep that found no ceiling")
    ordered = sorted(rows, key=lambda r: r["rate"])
    failed = [r for r in ordered if not r["sustained"]]
    if not failed:
        return {
            "ceiling": ordered[-1]["rate"],
            "ceiling_is_a_lower_bound": True,
            "why": "every rate on the ladder sustained served share 1.0000, "
                   "so the ceiling is at or above the ladder's top and this "
                   "figure is a LOWER BOUND rather than the ceiling. "
                   "Extending the ladder is the only thing that resolves it",
            "recoveries_above_the_ceiling": [],
            "non_monotone": False,
        }
    lowest_failing = failed[0]["rate"]
    below = [r for r in ordered if r["rate"] < lowest_failing and r["sustained"]]
    recoveries = [r["rate"] for r in ordered
                  if r["rate"] > lowest_failing and r["sustained"]]
    return {
        "ceiling": below[-1]["rate"] if below else None,
        "ceiling_is_a_lower_bound": False,
        "lowest_failing_rate": lowest_failing,
        "why": "the ceiling is the highest sustained rate BELOW the lowest "
               "failing one. Taking the highest sustained rate instead would "
               "read a recovery as the ceiling, which is the post hoc "
               "reading this rule was declared in advance to prevent",
        "recoveries_above_the_ceiling": recoveries,
        "non_monotone": bool(recoveries),
        "no_rate_sustained":
            None if below else
            "no rate below the lowest failing one sustained served share "
            "1.0000, so the path has no measured sustained rate on this "
            "ladder and the reference load is UNPROVEN rather than refuted",
    }


# --- declaration 5: per-rate host isolation --------------------------------

# PER RATE, not once at the start, and the reason is on the record: a
# start-of-day verification on 2026-12-26 recorded the host isolated and was
# false by 08:40Z the same morning, when the CloudBench cluster was stopped
# and a co-tenant started. A once-at-the-start check would have carried
# "isolated" through every rate in the sweep.
ISOLATION_IS_RECORDED_PER_RATE = True

ISOLATION_EVIDENCE_FIELDS = (
    "observed_at_utc",
    "active_kube_context",
    "co_tenants",
    "namespaces",
)


def check_isolation_evidence(iso):
    """Every field, present. A partial isolation record is not one.

    Timestamps must be UTC and say so: an earlier draft of this story's own
    spec mislabelled a local wall-clock instant as `Z` on a host running at
    UTC+0530, which is exactly the error a per-rate record exists to not
    make.
    """
    if iso is None:
        raise Refusal("a_rate_carries_no_isolation_evidence",
                      "no isolation record at all")
    missing = [f for f in ISOLATION_EVIDENCE_FIELDS if f not in iso]
    if missing:
        raise Refusal(
            "a_rate_carries_no_isolation_evidence",
            "the isolation record omits %s. A partial record cannot say the "
            "host was isolated, only that part of it was looked at"
            % (missing,))
    at = iso["observed_at_utc"]
    if not isinstance(at, str) or not at.endswith("Z"):
        raise Refusal(
            "a_rate_carries_no_isolation_evidence",
            "%r is not a UTC instant. This host runs at UTC+0530 and a local "
            "wall-clock time labelled Z has already been recorded once in "
            "this epic" % (at,))
    return True


# --- what this says about Story 10.3's binding condition -------------------

# The exact registered id, read from `records.py` rather than typed. Story
# 10.6's own spec calls it `harness_saturation_ruled_out_by_evidence`, which
# resolves to nothing: the registered id has no `_by_evidence` suffix. Cited
# correctly here and the discrepancy reported, because a declaration that
# cites a condition by a name the record does not carry has cited nothing.
BINDING_CONDITION_THIS_STORY_SERVES = "harness_saturation_ruled_out"


def binding_condition():
    for cond in records.reference_load()["binding_conditions"]:
        if cond["id"] == BINDING_CONDITION_THIS_STORY_SERVES:
            return cond
    raise Refusal(
        "a_rate_carries_no_positive_evidence",
        "%r is not a registered binding condition of the reference load"
        % BINDING_CONDITION_THIS_STORY_SERVES)


def build():
    cond = binding_condition()
    return {
        "story": "10.6 -- end-to-end load-path verification, "
                 "spec-calibration-records",
        "what_is_sought":
            "the highest offered rate at which served share remains exactly "
            "%s across the synchronous request path AND the asynchronous "
            "consumer's backlog does not grow, under a named "
            "connection-lifetime configuration"
            % ("%.4f" % SERVED_SHARE_FOR_A_SUSTAINED_RATE),
        "served_share": {
            "value_for_a_sustained_rate":
                SERVED_SHARE_FOR_A_SUSTAINED_RATE,
            "no_tolerance_and_it_is_enforced":
                "exact, and `rate_is_sustained` REFUSES a tolerance argument "
                "rather than only going without one, so the rule fails at "
                "the call site of anyone who reaches for one. Any unserved "
                "request is unmet demand, and the "
                "figure's purpose is the rate below which there is none. A "
                "tolerance would make the ceiling a function of the "
                "tolerance",
            "a_share_above_one_refuses":
                "more served than offered is a counting defect in the "
                "harness, not a ceiling, and clamping it would publish a "
                "sustained rate on the strength of a miscount",
            "synchronous_request_path": list(SYNCHRONOUS_REQUEST_PATH),
            "asynchronous_consumers": list(ASYNCHRONOUS_CONSUMERS),
            "served_share_is_silent_about_the_asynchronous_half":
                "`checkout` publishes an order-placed event to a durable "
                "subject and `orders` consumes it in queue-group mode, so a "
                "request returns once the event is PUBLISHED and not once "
                "the order is processed. A sustained rate therefore requires "
                "a second thing served share cannot express: the consumer's "
                "backlog must be no larger at the end of the window than at "
                "its start. Equality is admitted -- a steady non-zero "
                "backlog is a consumer keeping pace -- and any growth is "
                "not, however small",
            "corrected_service_names":
                "the first version of this declaration named `gateway`, "
                "`catalog`, `pricing` and `inventory`; three of those four "
                "do not exist in this benchmark. A declaration whose job is "
                "to pin what gets measured had pinned services nothing would "
                "measure, so the correction is recorded rather than quietly "
                "applied",
            "why_not_per_service":
                "the ceiling is set by whichever hop binds first, and which "
                "hop that is cannot be known in advance",
            "connection_lifetime_is_a_condition":
                "the figure is meaningful only attached to the "
                "configuration it was taken under. A later change "
                "invalidates it rather than scaling it",
        },
        "declaration_1_sweep_schedule": {
            "walked": SWEEP_IS_WALKED,
            "monotonicity_is_assumed": MONOTONICITY_IS_ASSUMED,
            "why":
                "bisection assumes served share is monotone in offered rate, "
                "which is exactly what a saturating path can violate. "
                "Walking assumes nothing and costs more, and the extra cost "
                "is the price of not assuming the answer",
            "ladder_multipliers_of_the_reference_load":
                list(LADDER_MULTIPLIERS_OF_THE_REFERENCE_LOAD),
            "ladder_is_derived_not_invented":
                "the rates are multiples of the ratified reference load, "
                "read from `records.reference_load()`, so the sweep is "
                "anchored to the load the baselines were taken at. No new "
                "rate threshold is registered here",
            "why_a_multiplier_below_one":
                "the question `does the path sustain the reference load` has "
                "a NO answer, and it must be measurable. A ladder starting "
                "at the reference load could only ever confirm it",
            "rates_at_one_pod": list(rate_ladder(1)),
        },
        "declaration_2_duration_and_repeats": {
            "steady_state_selection_rule_is_imported":
                "the last %g%% of each run's comparable samples, from "
                "`records.steady_state_selection()`. No new selection rule "
                "is introduced here and none may be"
                % (100 * records.SELECTION_FRACTION),
            "provisional": {k: provisional(k) for k in sorted(PROVISIONAL)},
            "budget_is_set": budget_is_set(),
            "what_that_blocks":
                "the sweep, and only the sweep. Every rule on this page "
                "ships, is tested and is in `make verify` without a budget, "
                "which is what makes the sweep graded rather than described "
                "when it eventually runs",
        },
        "declaration_3_refusals": {
            "each_refuses_the_rate":
                "not annotates it. Story 10.4b's campaign is the argument: a "
                "masked failure reads as a measurement, and a rate carrying "
                "a note nobody reads is a rate that will be quoted",
            "conditions": {k: dict(v) for k, v in sorted(RATE_REFUSALS.items())},
            "absent_evidence_refuses_too":
                "a missing restart count, marker reading, HPA listing or "
                "isolation record refuses as loudly as a bad one. A rate "
                "with no positive evidence is UNPROVEN, and this story's "
                "acceptance says an unproven row is not a pass",
        },
        "declaration_4_non_monotonicity": {
            "ceiling_is_the_lowest_failing_rate":
                CEILING_IS_THE_LOWEST_FAILING_RATE,
            "rule":
                "the ceiling is the highest sustained rate BELOW the lowest "
                "failing one. Recoveries above it are PUBLISHED BESIDE it, "
                "never folded into it",
            "why_declared_in_advance":
                "after seeing a recovery the tempting reading is that the "
                "fall was noise and the higher rate is the real ceiling, and "
                "that reading cannot be told apart from wishful thinking "
                "once the data is in front of you",
            "why_the_recovery_is_kept":
                "a path that fails at one rate and succeeds above it has "
                "told you something real about itself that a single number "
                "cannot carry",
            "an_all_sustaining_ladder_is_a_lower_bound":
                "if every rate sustains, the ceiling is at or above the "
                "ladder's top and the figure is a LOWER BOUND, not the "
                "ceiling",
        },
        "declaration_5_host_isolation": {
            "recorded_per_rate": ISOLATION_IS_RECORDED_PER_RATE,
            "required_fields": list(ISOLATION_EVIDENCE_FIELDS),
            "why_per_rate":
                "a start-of-day verification on 2026-12-26 recorded the host "
                "isolated and was false by 08:40Z the same morning, when the "
                "CloudBench cluster was stopped and a co-tenant started. A "
                "once-at-the-start check would have carried `isolated` "
                "through every rate in the sweep",
            "timestamps_are_utc_and_must_say_so":
                "this host runs at UTC+0530 and a local wall-clock time "
                "labelled Z has already been recorded once in this epic, in "
                "this story's own spec. A non-UTC instant refuses",
        },
        "binding_condition_this_serves": {
            "id": cond["id"],
            "requirement": cond["requirement"],
            "why": cond["why"],
            "state_today": "UNMET BY EVIDENCE for every figure the epic has "
                           "published, because nothing has measured the load "
                           "path's ceiling",
            "the_specs_own_name_for_it_resolves_to_nothing":
                "Story 10.6's spec calls this condition "
                "`harness_saturation_ruled_out_by_evidence`. The registered "
                "id carries no `_by_evidence` suffix, so that name resolves "
                "in no record. Cited here by the id the record actually "
                "carries",
        },
        "what_this_does_not_close":
            "the replica ceiling (10.7), the capacity ladder (10.8), and any "
            "baseline validity claim -- `p95LatencyMsValid` stays false, "
            "because the steadiness band is still provisional. Story 10.4c's "
            "MME provisionality rests on 10.4b's NOT ESTABLISHED and not on "
            "anything this story measures",
    }


def render(reg):
    out = []
    w = out.append
    w("# The load path's sustained rate: the rules, fixed before the sweep\n")
    w("*Generated by `loadpath.py --write`. Do not edit: "
      "`check-calibration` regenerates it and compares.*\n")
    w("Content hash `%s`.\n" % reg["registration"]["content_sha256"])
    w("## What is sought\n")
    w("%s.\n" % records.sentence(reg["what_is_sought"]))
    ss = reg["served_share"]
    w("*No tolerance:* %s.\n"
      % records.sentence(ss["no_tolerance_and_it_is_enforced"]))
    w("*Synchronous request path:* %s. *Asynchronous consumer:* %s.\n"
      % (", ".join("`%s`" % x for x in ss["synchronous_request_path"]),
         ", ".join("`%s`" % x for x in ss["asynchronous_consumers"])))
    w("*Served share is silent about the asynchronous half:* %s.\n"
      % records.sentence(
          ss["served_share_is_silent_about_the_asynchronous_half"]))
    w("*Corrected service names:* %s.\n"
      % records.sentence(ss["corrected_service_names"]))
    w("*Why not per service:* %s.\n"
      % records.sentence(ss["why_not_per_service"]))
    w("*Connection lifetime:* %s.\n"
      % records.sentence(ss["connection_lifetime_is_a_condition"]))

    d1 = reg["declaration_1_sweep_schedule"]
    w("## 1. The sweep schedule\n")
    w("Walked, not bisected. %s.\n" % records.sentence(d1["why"]))
    w("*Derived, not invented:* %s.\n"
      % records.sentence(d1["ladder_is_derived_not_invented"]))
    w("| multiplier of the reference load | offered rate at one pod |")
    w("|---|---|")
    for m, r in zip(d1["ladder_multipliers_of_the_reference_load"],
                    d1["rates_at_one_pod"]):
        w("| %g | %g req/s |" % (m, r))
    w("")
    w("*Why a multiplier below one:* %s.\n"
      % records.sentence(d1["why_a_multiplier_below_one"]))

    d2 = reg["declaration_2_duration_and_repeats"]
    w("## 2. Duration and repeats — PROVISIONAL\n")
    w("*Selection rule:* %s.\n"
      % records.sentence(d2["steady_state_selection_rule_is_imported"]))
    w("**The budget is not set, and three quantities therefore carry no "
      "value.**\n")
    w("| quantity | awaits | why it cannot be defaulted |")
    w("|---|---|---|")
    for name in sorted(d2["provisional"]):
        p = d2["provisional"][name]
        w("| `%s` | %s | %s |"
          % (name, p["awaits"], p["why_it_cannot_be_defaulted"]))
    w("")
    w("*What that blocks:* %s.\n"
      % records.sentence(d2["what_that_blocks"]))

    d3 = reg["declaration_3_refusals"]
    w("## 3. The refusals\n")
    w("Each refuses the rate, %s.\n"
      % records.sentence(d3["each_refuses_the_rate"]))
    w("| refusal | what it catches | why it refuses the rate |")
    w("|---|---|---|")
    for key in sorted(d3["conditions"]):
        c = d3["conditions"][key]
        w("| `%s` | %s | %s |" % (key, c["what"], c["why"]))
    w("")
    w("*Absent evidence:* %s.\n"
      % records.sentence(d3["absent_evidence_refuses_too"]))

    d4 = reg["declaration_4_non_monotonicity"]
    w("## 4. Non-monotonicity\n")
    w("%s. %s.\n" % (records.sentence(d4["rule"]),
                     records.sentence(d4["why_declared_in_advance"])))
    w("*Why the recovery is kept:* %s.\n"
      % records.sentence(d4["why_the_recovery_is_kept"]))
    w("*If every rate sustains:* %s.\n"
      % records.sentence(d4["an_all_sustaining_ladder_is_a_lower_bound"]))

    d5 = reg["declaration_5_host_isolation"]
    w("## 5. Host isolation, per rate\n")
    w("*Why per rate:* %s.\n" % records.sentence(d5["why_per_rate"]))
    w("*Required of every rate:* %s.\n"
      % ", ".join("`%s`" % f for f in d5["required_fields"]))
    w("*Timestamps:* %s.\n"
      % records.sentence(d5["timestamps_are_utc_and_must_say_so"]))

    bc = reg["binding_condition_this_serves"]
    w("## The binding condition this serves\n")
    w("`%s` — %s.\n" % (bc["id"], records.sentence(bc["requirement"])))
    w("*State today:* %s.\n" % records.sentence(bc["state_today"]))
    w("*A name that resolves to nothing:* %s.\n"
      % records.sentence(bc["the_specs_own_name_for_it_resolves_to_nothing"]))
    w("## What this does not close\n")
    w("%s.\n" % records.sentence(reg["what_this_does_not_close"]))
    w("## Refusals this module declares\n")
    w("| key |")
    w("|---|")
    for k in REFUSAL_KEYS:
        w("| `%s` |" % k)
    return "\n".join(out) + "\n"


def committed():
    with open(ARTIFACT) as fh:
        return json.load(fh)


PROVENANCE = (
    "the five declarations register together because the sweep is graded "
    "against all five at once. A ladder without its refusals admits a rate "
    "taken beside a co-tenant, and refusals without the non-monotonicity "
    "rule leave the ceiling to be chosen after the data is in",
    "any rate is offered. Every rule here was fixed before the sweep, which "
    "is what makes the sweep graded rather than described -- and the three "
    "quantities that are not fixed carry no value rather than a default, so "
    "no rule was set by omission",
)


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--write", action="store_true",
                    help="regenerate loadpath.json and LOADPATH.md")
    args = ap.parse_args(argv)
    if args.write:
        reg = records.register(build(), why_one_hash=PROVENANCE[0],
                               fixed_before=PROVENANCE[1])
        with open(ARTIFACT, "w") as fh:
            fh.write(json.dumps(reg, indent=2, sort_keys=True,
                                ensure_ascii=False) + "\n")
        with open(DOCUMENT, "w") as fh:
            fh.write(render(reg))
        print("wrote loadpath.json and LOADPATH.md (%s)"
              % reg["registration"]["content_sha256"][:12])
        return 0

    reg = committed()
    rebuilt = records.register(build(), why_one_hash=PROVENANCE[0],
                               fixed_before=PROVENANCE[1])
    if reg != rebuilt:
        print("loadpath.json is not what the tool renders: regenerate it "
              "with --write", file=sys.stderr)
        return 1
    if records.content_hash(reg) != reg["registration"]["content_sha256"]:
        print("loadpath.json's content hash does not recompute",
              file=sys.stderr)
        return 1
    with open(DOCUMENT) as fh:
        if fh.read() != render(reg):
            print("LOADPATH.md is not what the tool renders: regenerate it "
                  "with --write", file=sys.stderr)
            return 1
    print("ok  loadpath: 5 declarations, budget NOT set, %d provisional "
          "quantit(ies), sweep BLOCKED, hash %s"
          % (len(PROVISIONAL), reg["registration"]["content_sha256"][:12]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
