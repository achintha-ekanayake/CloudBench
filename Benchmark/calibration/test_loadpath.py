#!/usr/bin/env python3
"""Grades `loadpath.py`: Story 10.6's five declarations.

The sweep has not run and cannot, so what is graded is every rule the sweep
will be judged by -- each one against a case that would pass if the rule were
absent or inverted. A declaration nothing can fail is a description.
"""

import json
import os
import subprocess
import sys
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import loadpath  # noqa: E402
import records  # noqa: E402

RAISED = set()
_real = loadpath.Refusal.__init__


def _tracking(self, key, detail=""):
    RAISED.add(key)
    _real(self, key, detail)


loadpath.Refusal.__init__ = _tracking


def tearDownModule():
    declared = set(loadpath.REFUSAL_KEYS)
    missing = sorted(declared - RAISED)
    undeclared = sorted(RAISED - declared)
    problems = []
    if missing:
        problems.append("declared but never raised: %s" % missing)
    if undeclared:
        problems.append("raised but not declared: %s" % undeclared)
    if problems:
        raise AssertionError("; ".join(problems))


def good_evidence(**over):
    ev = {"restarts_on_the_request_path": 0,
          "autoscaler_owned_marker_set": False,
          "hpas_found": [],
          "backlog_at_window_start": 0,
          "backlog_at_window_end": 0,
          "isolation": {"observed_at_utc": "2026-12-26T13:16:41Z",
                        "active_kube_context": "kind-cloudbench",
                        "co_tenants": [],
                        "namespaces": ["cloudbench"]}}
    ev.update(over)
    return ev


class ServedShareIsExact(unittest.TestCase):

    def test_a_sustained_rate_needs_every_request_served(self):
        self.assertTrue(loadpath.rate_is_sustained(1000, 1000))

    def test_one_unserved_request_is_not_sustained(self):
        """The whole point of the exactness. 999999/1000000 is 0.999999, and
        a tolerance anywhere would admit it."""
        self.assertFalse(loadpath.rate_is_sustained(1000000, 999999))

    def test_there_is_no_tolerance_constant_to_widen(self):
        self.assertEqual(loadpath.SERVED_SHARE_FOR_A_SUSTAINED_RATE, 1.0)

    def test_offering_a_tolerance_is_refused_at_the_call_site(self):
        """The rule is ENFORCED, not merely gone without. A later caller
        meeting a rate that failed by one request in a million will reach for
        a tolerance, and that reach must fail where it is made."""
        for bad in (0.001, 0.0, 1, "1%"):
            with self.assertRaises(loadpath.Refusal) as c:
                loadpath.rate_is_sustained(1000000, 999999, tolerance=bad)
            self.assertEqual(c.exception.key,
                             "the_served_share_rule_admits_no_tolerance")

    def test_no_tolerance_still_answers(self):
        """The discriminating half: a function that refused every call would
        pass the case above."""
        self.assertTrue(loadpath.rate_is_sustained(10, 10, tolerance=None))

    def test_more_served_than_offered_is_refused_not_clamped(self):
        """Clamping would publish a sustained rate from a miscount."""
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.served_share(100, 101)
        self.assertEqual(c.exception.key, "a_served_share_is_not_a_share")

    def test_a_zero_denominator_is_refused(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.served_share(0, 0)
        self.assertEqual(c.exception.key, "a_served_share_is_not_a_share")

    def test_the_share_is_the_quotient(self):
        self.assertAlmostEqual(loadpath.served_share(400, 300), 0.75)


class TheLadderIsDerivedFromTheRatifiedLoad(unittest.TestCase):

    def test_the_rates_are_multiples_of_the_registered_reference_load(self):
        """Derived, not typed: a change to the ratified load must move these
        rates, or the sweep is anchored to a number invented here."""
        per_pod = records.reference_load()[
            "value_per_pod_requests_per_second"]
        want = tuple(m * per_pod
                     for m in loadpath.LADDER_MULTIPLIERS_OF_THE_REFERENCE_LOAD)
        self.assertEqual(loadpath.rate_ladder(1), want)

    def test_the_ladder_scales_with_the_pod_count(self):
        """The reference load is PER POD and the ceiling is an aggregate."""
        one = loadpath.rate_ladder(1)
        three = loadpath.rate_ladder(3)
        self.assertEqual(three, tuple(r * 3 for r in one))

    def test_the_ladder_reaches_below_the_reference_load(self):
        """`does the path sustain the reference load` must have a measurable
        NO answer -- a ladder starting at 1.0 could only confirm it."""
        self.assertTrue(
            any(m < 1.0
                for m in loadpath.LADDER_MULTIPLIERS_OF_THE_REFERENCE_LOAD))

    def test_the_ladder_reaches_above_it_too(self):
        self.assertTrue(
            any(m > 1.0
                for m in loadpath.LADDER_MULTIPLIERS_OF_THE_REFERENCE_LOAD))

    def test_the_reference_load_itself_is_on_the_ladder(self):
        self.assertIn(1.0, loadpath.LADDER_MULTIPLIERS_OF_THE_REFERENCE_LOAD)

    def test_zero_pods_is_refused(self):
        with self.assertRaises(loadpath.Refusal):
            loadpath.rate_ladder(0)

    def test_the_sweep_is_walked_and_assumes_no_monotonicity(self):
        """Bisection would assume the thing a saturating path violates."""
        self.assertTrue(loadpath.SWEEP_IS_WALKED)
        self.assertFalse(loadpath.MONOTONICITY_IS_ASSUMED)


class TheBudgetIsNotSetAndNothingDefaultsAroundIt(unittest.TestCase):

    def test_the_budget_is_not_set(self):
        self.assertFalse(loadpath.budget_is_set())

    def test_the_sweep_refuses_to_start(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.require_budget()
        self.assertEqual(c.exception.key, "a_budget_has_not_been_set")

    def test_every_provisional_quantity_carries_no_value(self):
        for name in loadpath.PROVISIONAL:
            block = loadpath.provisional(name)
            self.assertFalse(block["has_a_value"])
            self.assertIn("awaits", block)
            self.assertNotIn("value", block)

    def test_every_provisional_quantity_names_what_it_awaits(self):
        for name in loadpath.PROVISIONAL:
            self.assertTrue(loadpath.provisional(name)["awaits"].strip())
            self.assertTrue(loadpath.provisional(name)
                            ["why_it_cannot_be_defaulted"].strip())

    def test_an_undeclared_quantity_is_refused(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.provisional("per_rate_duration")
        self.assertEqual(c.exception.key, "a_provisional_quantity_has_no_value")

    def test_the_three_budget_quantities_are_the_declared_ones(self):
        self.assertEqual(
            sorted(loadpath.PROVISIONAL),
            ["ladder_extent_above_the_reference_load",
             "per_rate_duration_seconds", "repeats_per_rate"])

    def test_the_selection_rule_is_imported_not_restated(self):
        """No new selection rule may be introduced here. Proved by reading
        the fraction out of `records.py` and finding it in the artifact's own
        sentence, so a second copy would disagree."""
        reg = loadpath.committed()
        sentence = reg["declaration_2_duration_and_repeats"][
            "steady_state_selection_rule_is_imported"]
        self.assertIn("%g%%" % (100 * records.SELECTION_FRACTION), sentence)


class EveryRefusalRefusesTheRate(unittest.TestCase):

    def test_clean_evidence_is_admissible(self):
        """The discriminating case: a checker that refused everything would
        pass every case below and be useless."""
        self.assertTrue(loadpath.check_rate_admissible(good_evidence()))

    def test_a_restart_refuses_the_rate(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.check_rate_admissible(
                good_evidence(restarts_on_the_request_path=1))
        self.assertEqual(c.exception.key,
                         "a_restart_occurred_on_the_request_path")

    def test_a_missing_restart_count_refuses_rather_than_reading_as_zero(self):
        """The hole this closes: absent evidence is not evidence of absence."""
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.check_rate_admissible(
                good_evidence(restarts_on_the_request_path=None))
        self.assertEqual(c.exception.key, "a_rate_carries_no_positive_evidence")

    def test_a_set_marker_refuses_the_rate(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.check_rate_admissible(
                good_evidence(autoscaler_owned_marker_set=True))
        self.assertEqual(c.exception.key,
                         "an_autoscaler_owned_marker_is_set")

    def test_a_missing_marker_reading_refuses(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.check_rate_admissible(
                good_evidence(autoscaler_owned_marker_set=None))
        self.assertEqual(c.exception.key, "a_rate_carries_no_positive_evidence")

    def test_an_existing_hpa_refuses_the_rate(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.check_rate_admissible(good_evidence(hpas_found=["cat"]))
        self.assertEqual(c.exception.key, "an_existing_hpa_was_found")

    def test_a_missing_hpa_listing_refuses(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.check_rate_admissible(good_evidence(hpas_found=None))
        self.assertEqual(c.exception.key, "a_rate_carries_no_positive_evidence")

    def test_a_co_tenant_refuses_the_rate(self):
        ev = good_evidence()
        ev["isolation"]["co_tenants"] = ["drake-teastore-control-plane"]
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.check_rate_admissible(ev)
        self.assertEqual(c.exception.key,
                         "a_co_tenant_was_present_at_this_rate")

    def test_a_rate_with_no_isolation_record_refuses(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.check_rate_admissible(good_evidence(isolation=None))
        self.assertEqual(c.exception.key,
                         "a_rate_carries_no_isolation_evidence")

    def test_every_declared_condition_has_a_what_and_a_why(self):
        for key, cond in loadpath.RATE_REFUSALS.items():
            self.assertTrue(cond["what"].strip(), key)
            self.assertTrue(cond["why"].strip(), key)

    def test_every_declared_condition_is_a_declared_refusal_key(self):
        for key in loadpath.RATE_REFUSALS:
            self.assertIn(key, loadpath.REFUSAL_KEYS)


class TheAsynchronousHalfIsMeasuredSeparately(unittest.TestCase):
    """Served share cannot speak for `orders`, which consumes order-placed
    events from a durable subject. A request returns once the event is
    published."""

    def test_the_service_names_are_the_real_ones(self):
        """The first version of this declaration named three services that do
        not exist. A declaration whose job is to pin what gets measured must
        name what is there."""
        self.assertEqual(loadpath.SYNCHRONOUS_REQUEST_PATH,
                         ("frontend", "catalog", "checkout"))
        self.assertEqual(loadpath.ASYNCHRONOUS_CONSUMERS, ("orders",))
        for invented in ("gateway", "pricing", "inventory"):
            self.assertNotIn(invented, loadpath.THE_SERVICES)

    def test_orders_is_not_on_the_synchronous_path(self):
        """The distinction the second condition exists for."""
        self.assertNotIn("orders", loadpath.SYNCHRONOUS_REQUEST_PATH)
        self.assertIn("orders", loadpath.ASYNCHRONOUS_CONSUMERS)

    def test_a_steady_backlog_is_sustainable(self):
        """Equality is admitted: a consumer keeping pace with a queue it
        never empties is keeping pace."""
        self.assertTrue(loadpath.async_backlog_is_bounded(12, 12))
        self.assertTrue(loadpath.async_backlog_is_bounded(12, 3))

    def test_any_growth_is_not_sustainable(self):
        """However small: the figure sought is the rate below which there is
        no unmet demand, and deferred demand is unmet demand."""
        self.assertFalse(loadpath.async_backlog_is_bounded(12, 13))

    def test_a_growing_backlog_refuses_the_rate(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.check_rate_admissible(
                good_evidence(backlog_at_window_end=7))
        self.assertEqual(c.exception.key,
                         "the_asynchronous_consumer_fell_behind")

    def test_a_missing_backlog_reading_refuses(self):
        """A rate with no backlog observation has not been shown to drain."""
        for field in ("backlog_at_window_start", "backlog_at_window_end"):
            with self.assertRaises(loadpath.Refusal) as c:
                loadpath.check_rate_admissible(good_evidence(**{field: None}))
            self.assertEqual(c.exception.key,
                             "a_rate_carries_no_positive_evidence")

    def test_a_negative_backlog_is_refused(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.async_backlog_is_bounded(0, -1)
        self.assertEqual(c.exception.key, "a_served_share_is_not_a_share")

    def test_a_fully_served_rate_can_still_be_refused(self):
        """The whole point: served share 1.0000 and a growing backlog is a
        rate the synchronous half calls sustained and the asynchronous half
        does not."""
        self.assertTrue(loadpath.rate_is_sustained(1000, 1000))
        with self.assertRaises(loadpath.Refusal):
            loadpath.check_rate_admissible(
                good_evidence(backlog_at_window_end=1))

    def test_the_document_names_the_asynchronous_half(self):
        with open(loadpath.DOCUMENT) as fh:
            doc = fh.read()
        self.assertIn("`orders`", doc)
        self.assertIn("Asynchronous consumer", doc)


class TheIsolationRecordIsPerRateAndComplete(unittest.TestCase):

    def test_it_is_declared_per_rate(self):
        self.assertTrue(loadpath.ISOLATION_IS_RECORDED_PER_RATE)

    def test_a_complete_record_is_accepted(self):
        self.assertTrue(
            loadpath.check_isolation_evidence(
                good_evidence()["isolation"]))

    def test_a_partial_record_is_refused_field_by_field(self):
        """Each field in turn, so a checker that happened to require only one
        of them fails on the others."""
        for field in loadpath.ISOLATION_EVIDENCE_FIELDS:
            iso = dict(good_evidence()["isolation"])
            del iso[field]
            with self.assertRaises(loadpath.Refusal) as c:
                loadpath.check_isolation_evidence(iso)
            self.assertEqual(c.exception.key,
                             "a_rate_carries_no_isolation_evidence")
            self.assertIn(field, c.exception.detail)

    def test_a_local_wall_clock_time_is_refused(self):
        """The error this epic has already made once: a UTC+0530 wall clock
        labelled Z. An instant with no Z refuses."""
        iso = dict(good_evidence()["isolation"])
        iso["observed_at_utc"] = "2026-12-26T18:46:41"
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.check_isolation_evidence(iso)
        self.assertEqual(c.exception.key,
                         "a_rate_carries_no_isolation_evidence")
        self.assertIn("UTC+0530", c.exception.detail)

    def test_a_non_string_instant_is_refused(self):
        iso = dict(good_evidence()["isolation"])
        iso["observed_at_utc"] = 1766755001
        with self.assertRaises(loadpath.Refusal):
            loadpath.check_isolation_evidence(iso)


class TheCeilingIsTheLowestFailingRate(unittest.TestCase):

    def rows(self, *pairs):
        return [{"rate": r, "sustained": s} for r, s in pairs]

    def test_a_monotone_sweep_gives_the_highest_sustained_rate(self):
        got = loadpath.sustained_ceiling(
            self.rows((50, True), (100, True), (150, False), (200, False)))
        self.assertEqual(got["ceiling"], 100)
        self.assertFalse(got["non_monotone"])

    def test_a_recovery_does_not_raise_the_ceiling(self):
        """THE case the rule exists for, and the one that discriminates it
        from `max(sustained)`: 200 sustains above a failure at 150, and the
        ceiling is still 100."""
        got = loadpath.sustained_ceiling(
            self.rows((50, True), (100, True), (150, False), (200, True)))
        self.assertEqual(got["ceiling"], 100)
        self.assertEqual(got["lowest_failing_rate"], 150)
        self.assertEqual(got["recoveries_above_the_ceiling"], [200])
        self.assertTrue(got["non_monotone"])

    def test_the_recovery_is_published_not_dropped(self):
        got = loadpath.sustained_ceiling(
            self.rows((100, True), (150, False), (200, True), (250, True)))
        self.assertEqual(got["recoveries_above_the_ceiling"], [200, 250])

    def test_row_order_does_not_change_the_answer(self):
        shuffled = self.rows((200, True), (50, True), (150, False),
                             (100, True))
        self.assertEqual(loadpath.sustained_ceiling(shuffled)["ceiling"], 100)

    def test_an_all_sustaining_ladder_is_a_lower_bound(self):
        got = loadpath.sustained_ceiling(
            self.rows((50, True), (100, True), (200, True)))
        self.assertEqual(got["ceiling"], 200)
        self.assertTrue(got["ceiling_is_a_lower_bound"])

    def test_a_ladder_that_fails_at_its_lowest_rate_has_no_ceiling(self):
        """Not zero, and not the lowest rate: UNPROVEN. A ceiling of 0 would
        read as a measured figure."""
        got = loadpath.sustained_ceiling(
            self.rows((50, False), (100, False)))
        self.assertIsNone(got["ceiling"])
        self.assertIn("UNPROVEN", got["no_rate_sustained"])

    def test_an_empty_sweep_is_refused(self):
        with self.assertRaises(loadpath.Refusal) as c:
            loadpath.sustained_ceiling([])
        self.assertEqual(c.exception.key,
                         "a_ceiling_was_asked_for_from_an_empty_sweep")


class TheBindingConditionIsCitedByItsRegisteredId(unittest.TestCase):

    def test_the_cited_id_resolves_in_the_reference_load(self):
        """The pitfall this closes: a declared path that resolves in no
        committed record. Asserted positively, not by a refusal on an
        unknown id."""
        ids = [c["id"]
               for c in records.reference_load()["binding_conditions"]]
        self.assertIn(loadpath.BINDING_CONDITION_THIS_STORY_SERVES, ids)
        self.assertEqual(loadpath.binding_condition()["id"],
                         loadpath.BINDING_CONDITION_THIS_STORY_SERVES)

    def test_the_specs_own_name_for_it_resolves_in_nothing(self):
        """Why the artifact reports the discrepancy rather than copying the
        spec's wording."""
        ids = [c["id"]
               for c in records.reference_load()["binding_conditions"]]
        self.assertNotIn("harness_saturation_ruled_out_by_evidence", ids)

    def test_an_unregistered_id_is_refused(self):
        real = loadpath.BINDING_CONDITION_THIS_STORY_SERVES
        loadpath.BINDING_CONDITION_THIS_STORY_SERVES = "not_a_condition"
        try:
            with self.assertRaises(loadpath.Refusal) as c:
                loadpath.binding_condition()
            self.assertEqual(c.exception.key,
                             "a_rate_carries_no_positive_evidence")
        finally:
            loadpath.BINDING_CONDITION_THIS_STORY_SERVES = real

    def test_the_requirement_text_is_the_registered_one(self):
        reg = loadpath.committed()
        self.assertEqual(reg["binding_condition_this_serves"]["requirement"],
                         loadpath.binding_condition()["requirement"])


class TheArtifactAndDocumentAgree(unittest.TestCase):

    @classmethod
    def setUpClass(cls):
        cls.reg = loadpath.committed()

    def test_the_content_hash_recomputes(self):
        self.assertEqual(records.content_hash(self.reg),
                         self.reg["registration"]["content_sha256"])

    def test_the_document_is_what_the_tool_renders(self):
        with open(loadpath.DOCUMENT) as fh:
            self.assertEqual(fh.read(), render_now(self.reg))

    def test_all_five_declarations_are_present(self):
        for n in range(1, 6):
            keys = [k for k in self.reg
                    if k.startswith("declaration_%d_" % n)]
            self.assertEqual(len(keys), 1,
                             "declaration %d is missing or duplicated" % n)

    def test_every_refusal_key_is_in_the_rendered_document(self):
        """Computing a refusal is not publishing it."""
        with open(loadpath.DOCUMENT) as fh:
            doc = fh.read()
        for k in loadpath.REFUSAL_KEYS:
            self.assertIn("`%s`" % k, doc)

    def test_the_rates_are_in_the_rendered_document(self):
        with open(loadpath.DOCUMENT) as fh:
            doc = fh.read()
        for r in loadpath.rate_ladder(1):
            self.assertIn("%g req/s" % r, doc)

    def test_the_document_says_the_budget_is_not_set(self):
        with open(loadpath.DOCUMENT) as fh:
            self.assertIn("The budget is not set", fh.read())

    def test_the_bare_gate_refuses_a_falsified_document(self):
        with open(loadpath.DOCUMENT) as fh:
            original = fh.read()
        try:
            with open(loadpath.DOCUMENT, "w") as fh:
                fh.write(original.replace("Content hash", "Content hsah", 1))
            proc = subprocess.run(
                [sys.executable, os.path.join(HERE, "loadpath.py")],
                capture_output=True, text=True)
            self.assertEqual(proc.returncode, 1)
            self.assertIn("--write", proc.stderr)
        finally:
            with open(loadpath.DOCUMENT, "w") as fh:
                fh.write(original)

    def test_the_bare_gate_passes_unfalsified(self):
        proc = subprocess.run(
            [sys.executable, os.path.join(HERE, "loadpath.py")],
            capture_output=True, text=True)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertIn("ok  loadpath", proc.stdout)

    def test_no_baseline_validity_claim_is_made(self):
        text = json.dumps(self.reg)
        self.assertIn("p95LatencyMsValid` stays false", text)


def render_now(reg):
    return loadpath.render(reg)


if __name__ == "__main__":
    unittest.main(verbosity=2)
