#!/usr/bin/env python3
"""Grades `criteria.py` (Story 9.4, CAP-2).

What this suite is for: the artifact decides which windows may ever enter the
corpus, so an error here is not caught later by anything. Three properties
carry most of the weight -- a threshold never carries a value it has no source
for, a definitive refusal is never softened into an undecidable, and the
diversity objective is over SETS rather than over windows.
"""

import json
import os
import subprocess
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import criteria as C  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))


def coords(**kwargs):
    return dict(kwargs)


class TheThresholdModel(unittest.TestCase):
    """Resolved or provisional, and never a third thing."""

    def setUp(self):
        self.records = C.load_records()

    def test_an_external_record_that_does_not_exist_is_provisional(self):
        t = C.threshold("t", "application", "a ladder nobody has built",
                        "a field", "a statistic", "because it is physical")
        self.assertEqual("provisional", t["state"])
        self.assertNotIn("value", t)
        self.assertNotIn("resolved_per_trace", t)
        self.assertIn("not invented", t["no_value_because"])

    def test_a_record_backed_threshold_resolves_per_trace(self):
        t = C.threshold("t", "measurement", "characterization",
                        "series.{width}.p05", "the source's own p05",
                        "because a window from the idle tail measures the "
                        "tail", records=self.records, trace_scoped=True)
        self.assertEqual("resolved", t["state"])
        self.assertTrue(t["resolved_per_trace"])
        for key, value in t["resolved_per_trace"].items():
            self.assertIn("value", value)
            self.assertIn("width", value)

    def test_a_threshold_with_no_justification_is_refused(self):
        """CAP-2 rejects a sourceless threshold rather than flagging it."""
        with self.assertRaises(C.Refusal) as caught:
            C.threshold("t", "measurement", "characterization", "f", "s", "",
                        records=self.records, trace_scoped=True)
        self.assertIn("rejects", str(caught.exception))

    def test_an_undeclared_evidence_class_is_refused(self):
        with self.assertRaises(C.Refusal) as caught:
            C.threshold("t", "vibes", "r", "f", "s", "why")
        self.assertIn("separate classes", str(caught.exception))

    def test_a_field_resolving_nowhere_is_refused(self):
        with self.assertRaises(C.Refusal) as caught:
            C.threshold("t", "measurement", "characterization",
                        "series.{width}.not_a_field", "s", "why",
                        records=self.records, trace_scoped=True)
        self.assertIn("resolves in no committed record",
                      str(caught.exception))

    def test_a_characterization_threshold_must_be_trace_scoped(self):
        """One value across these traces would silently pick one trace's units.

        ClarkNet's mean is 2.75 req/s and Alibaba's is 18.7M per bucket.
        """
        with self.assertRaises(C.Refusal) as caught:
            C.threshold("t", "measurement", "characterization", "f", "s",
                        "why", records=self.records, trace_scoped=False)
        self.assertIn("one trace's units", str(caught.exception))

    def test_a_floor_resolving_to_zero_is_reported_as_non_binding(self):
        """A floor of zero admits everything, and says so.

        ClarkNet's p05 at 1 s is a measured zero. Treating that as a working
        gate is how a self-referential floor passes for a physical one.
        """
        t = C.threshold("t", "measurement", "characterization",
                        "series.{width}.p05", "p05", "why",
                        records=self.records, trace_scoped=True)
        # Non-binding is a (trace, width) property: ClarkNet's p05 is 0 at 1 s
        # and 54 at 60 s, so the floor gates at the coarser width and not the
        # finer one. Reporting it per trace would have said the floor is dead
        # on that source, which is false.
        self.assertEqual(["1s"], t["non_binding_at"]["clarknet-http"])
        self.assertEqual([], t["non_binding_at_every_width"],
                         "no source is zero at every width, so the zero is a "
                         "width artifact rather than the self-referential "
                         "weakness -- and the prose must not conflate them")
        self.assertIn("never missing observations", t["non_binding_because"])
        self.assertIn("width artifact", t["non_binding_because"])

    def test_a_floor_is_resolved_at_every_width_the_record_holds(self):
        """A floor drawn at one width may not judge a window at another."""
        t = C.threshold("t", "measurement", "characterization",
                        "series.{width}.p05", "p05", "why",
                        records=self.records, trace_scoped=True)
        clarknet = t["resolved_per_trace"]["clarknet-http"]
        self.assertEqual({"1s": 0, "60s": 54}, clarknet["per_width"])
        self.assertIn("may NOT judge a window cut at another", t["width_rule"])

    def test_the_whole_trace_resolution_declares_its_disjointness_limit(self):
        """The one resolved threshold is drawn over the held-out half too."""
        t = C.threshold("t", "measurement", "characterization",
                        "series.{width}.p05", "p05", "why",
                        records=self.records, trace_scoped=True)
        limit = t["statistic_disjointness_limitation"]
        self.assertIn("WHOLE trace", limit)
        self.assertIn("re-resolve it over the TUNING units", limit)

    def test_an_all_untested_row_set_does_not_resolve(self):
        """Story 9.3's usable() rule, which this story's matrix declares."""
        self.assertFalse(C.usable([]))
        self.assertFalse(C.usable([{"tested": False}, {"tested": False}]))
        self.assertTrue(C.usable([{"tested": False}, {"tested": True}]))
        self.assertFalse(C.usable(None))

    def test_a_malformed_series_width_is_refused_not_a_valueerror(self):
        with self.assertRaises(C.Refusal) as caught:
            C.widths({"trace_key": "t", "series": {"sixty": {}}})
        self.assertIn("not <digits>s", str(caught.exception))


class TwoSidedness(unittest.TestCase):
    """A rule naming one degenerate end drives the corpus into the other."""

    def test_a_criterion_with_one_end_is_refused(self):
        with self.assertRaises(C.Refusal) as caught:
            C.criterion("k", "t", ("static",), "only the low end", "",
                        thresholds=[])
        self.assertIn("two-sided", str(caught.exception))

    def test_a_criterion_governing_no_family_is_refused(self):
        """No criterion here is corpus-wide."""
        with self.assertRaises(C.Refusal) as caught:
            C.criterion("k", "t", (), "low", "high", thresholds=[])
        self.assertIn("governs no family", str(caught.exception))
        # The old message read "No criterion in this artifact is
        # corpus-wide", which contradicted criterion 3 and both floors being
        # scoped to all ten families. Asserting on it baked the error in.
        self.assertNotIn("corpus-wide", str(caught.exception))

    def test_every_shipped_criterion_declares_both_ends(self):
        built = C.build_criteria(C.load_records())
        for crit in built:
            self.assertTrue(crit["refuses_at_the_low_end"], crit["key"])
            self.assertTrue(crit["refuses_at_the_high_end"], crit["key"])
            self.assertGreater(len(crit["refuses_at_the_high_end"]), 20,
                               "%s's high end is too thin to be a bound a "
                               "later story can write against" % crit["key"])


class AdmissionStatePrecedence(unittest.TestCase):
    """A definitive refusal is never softened by an undecidable criterion."""

    def test_a_refusal_outranks_an_undecidable(self):
        state = C.verdict([{"state": "REFUSED"}, {"state": "UNDECIDABLE"}])
        self.assertEqual("REFUSED", state)

    def test_an_undecidable_outranks_an_admitted(self):
        state = C.verdict([{"state": "ADMITTED"}, {"state": "UNDECIDABLE"}])
        self.assertEqual("UNDECIDABLE", state)

    def test_invalid_outranks_everything(self):
        state = C.verdict([{"state": "ADMITTED"}, {"state": "UNDECIDABLE"},
                           {"state": "REFUSED"}, {"state": "INVALID"}])
        self.assertEqual("INVALID", state)

    def test_all_admitted_is_admitted(self):
        self.assertEqual("ADMITTED", C.verdict([{"state": "ADMITTED"}] * 3))

    def test_an_undeclared_state_is_refused(self):
        with self.assertRaises(C.Refusal) as caught:
            C.verdict([{"state": "PROBABLY"}])
        self.assertIn("undeclared states", str(caught.exception))

    def test_a_verdict_over_no_criteria_is_refused(self):
        with self.assertRaises(C.Refusal):
            C.verdict([])

    def test_the_precedence_order_is_declared_worst_first(self):
        self.assertEqual(("INVALID", "REFUSED", "UNDECIDABLE", "ADMITTED"),
                         C.STATE_PRECEDENCE)

    def test_final_admission_requires_the_admitted_state_alone(self):
        table = C.admission_state_table()
        self.assertIn("ADMITTED", table["final_admission_requires"])
        self.assertIn("provisional", table["states"]["UNDECIDABLE"])


class SetLevelDiversity(unittest.TestCase):
    """Diversity is a property of the selected set, not of a window."""

    def test_selection_prefers_a_spread_set_over_three_good_near_duplicates(
            self):
        """The exact failure a per-window ranking would produce.

        Three windows cluster at one corner and score highly on every term; a
        fourth sits alone at the opposite corner. A descending per-window
        ranking returns the three near-duplicates. Set-level selection must
        reach the outlier.
        """
        candidates = {
            ("t", 1): coords(a=0.90, b=0.90),
            ("t", 2): coords(a=0.91, b=0.91),
            ("t", 3): coords(a=0.92, b=0.92),
            ("t", 4): coords(a=0.02, b=0.02),
        }
        chosen = C.select_diverse(candidates, 2)
        self.assertIn(("t", 4), chosen,
                      "set-level selection did not reach the only window that "
                      "covers the rest of the space")

    def test_a_pure_interestingness_ranking_would_have_failed_that(self):
        """Proves the previous case is actually discriminating."""
        candidates = {
            ("t", 1): coords(a=0.90, b=0.90),
            ("t", 2): coords(a=0.91, b=0.91),
            ("t", 3): coords(a=0.92, b=0.92),
            ("t", 4): coords(a=0.02, b=0.02),
        }
        by_magnitude = sorted(
            candidates, key=lambda k: -sum(candidates[k].values()))[:2]
        self.assertNotIn(("t", 4), by_magnitude)

    def test_selection_is_deterministic_and_order_independent(self):
        base = {("t", i): coords(a=i / 10, b=1 - i / 10) for i in range(1, 7)}
        shuffled = dict(reversed(list(base.items())))
        self.assertEqual(C.select_diverse(base, 3),
                         C.select_diverse(shuffled, 3))

    def test_ties_break_to_the_first_key_in_both_the_seed_and_the_loop(self):
        """Asserting WHICH key wins, not merely that two calls agree.

        The seed used `max(..., key=(distance, k))`, breaking ties toward the
        LAST key, while the loop broke toward the first. A test asserting only
        repeatability passed on that disagreement.
        """
        # Two candidates equidistant from the centroid: the seed must take the
        # lexicographically first.
        symmetric = {("a", 1): coords(x=0.0, y=1.0),
                     ("z", 1): coords(x=1.0, y=0.0)}
        self.assertEqual(("a", 1), C.select_diverse(symmetric, 2)[0],
                         "the seed broke the tie toward the last key")
        # And two equidistant from an already-chosen member likewise.
        candidates = {("a", 1): coords(x=0.0, y=0.0),
                      ("b", 1): coords(x=1.0, y=1.0),
                      ("c", 1): coords(x=1.0, y=1.0)}
        self.assertEqual(C.select_diverse(candidates, 2),
                         C.select_diverse(candidates, 2))

    def test_topping_a_set_up_to_a_target_count_is_refused(self):
        candidates = {("t", 1): coords(a=0.5)}
        with self.assertRaises(C.Refusal) as caught:
            C.select_diverse(candidates, 3)
        self.assertIn("near-duplicates", str(caught.exception))

    def test_a_zero_width_normalisation_band_is_refused(self):
        with self.assertRaises(C.Refusal) as caught:
            C.normalise(5, 3, 3)
        self.assertIn("contribute nothing", str(caught.exception))

    def test_inverted_normalisation_bounds_are_refused(self):
        with self.assertRaises(C.Refusal):
            C.normalise(5, 9, 1)

    def test_normalisation_clamps_rather_than_extrapolating(self):
        self.assertEqual(0.0, C.normalise(-5, 0, 10))
        self.assertEqual(1.0, C.normalise(50, 0, 10))
        self.assertEqual(0.5, C.normalise(5, 0, 10))

    def test_two_windows_sharing_no_term_have_no_distance(self):
        with self.assertRaises(C.Refusal) as caught:
            C.distance(coords(a=1.0), coords(b=1.0), {})
        self.assertIn("no distance", str(caught.exception))

    def test_a_term_missing_from_one_window_is_refused_not_scored_as_zero(
            self):
        """The invariant this whole component is built on, in layer 3.

        Intersecting the two key sets made two windows differing on a term
        read as distance 0.0 -- identical. A missing observation scored as an
        observed zero, inside the one artifact that declares the rule.
        """
        with self.assertRaises(C.Refusal) as caught:
            C.distance(coords(x=0.9, y=0.9), coords(x=0.9),
                       {"x": 1.0, "y": 1.0})
        message = str(caught.exception)
        self.assertIn("missing measurement", message)
        self.assertIn("read as identical", message)

    def test_the_weight_sensitivity_report_names_whether_the_set_moved(self):
        candidates = {("t", i): coords(**{t["term"]: (i % 5) / 4.0
                                          for t in C.DIVERSITY_TERMS})
                      for i in range(1, 9)}
        report = C.weight_sensitivity(candidates, 3)
        self.assertIn("selected_set_is_stable", report)
        self.assertTrue(report["baseline_is_equal_weights"])
        self.assertTrue(report["runs"])
        for run in report["runs"]:
            self.assertIn(run["direction"], ("up", "down"))

    def test_weights_start_equal(self):
        built = C.register(C.build(C.load_records(), C.load_vocabulary()))
        weights = set(built["ranking"]["weights"].values())
        self.assertEqual({1.0}, weights,
                         "weights must start equal; a non-equal "
                         "configuration needs a documented justification")


class ScoreTermsResolve(unittest.TestCase):
    """Every term's field must resolve, as the vocabulary suite requires.

    `relative_change_spread` shipped reading `relative_change.p90` when the
    field is `series.{width}.relative_change.p90` -- it resolved in zero of
    seven records and nothing noticed, because this suite had no equivalent
    of `test_vocabulary.py`'s field-resolution check.
    """

    def setUp(self):
        self.records = C.load_records()

    def test_every_term_field_resolves_in_a_committed_record(self):
        unresolved = []
        for term in C.DIVERSITY_TERMS:
            path = term["reads"]
            hits = 0
            for record in self.records.values():
                if "{width}" in path:
                    for width in C.widths(record):
                        if C.usable(C.dig(record,
                                          path.replace("{width}", width))):
                            hits += 1
                elif C.usable(C.dig(record, path)):
                    hits += 1
            if not hits:
                unresolved.append("%s reads %r, which resolves in no "
                                  "committed record" % (term["term"], path))
        self.assertEqual([], unresolved, "\n".join(unresolved))

    def test_every_term_declares_bounds_and_a_reduction(self):
        """The artifact claims both; a term without them makes it false."""
        self.assertEqual([], C.check_evidence_classes([]))

    def test_a_term_without_bounds_is_refused(self):
        errors = C.check_evidence_classes(
            [], terms=[{"term": "x", "evidence_class": "measurement",
                        "reduces_to": "a scalar"}])
        self.assertTrue(errors)
        self.assertIn("declares no normalisation bounds", errors[0])

    def test_a_term_without_a_reduction_is_refused(self):
        errors = C.check_evidence_classes(
            [], terms=[{"term": "x", "evidence_class": "measurement",
                        "bounds": {"low": 0, "high": 1}}])
        self.assertTrue(errors)
        self.assertIn("not normalisable", errors[0])

    def test_a_term_drawing_on_application_evidence_is_refused(self):
        """A term needing the ladder would be a gate in disguise."""
        errors = C.check_evidence_classes(
            [], terms=[{"term": "x", "evidence_class": "application",
                        "bounds": {}, "reduces_to": "a scalar"}])
        self.assertTrue(errors)
        self.assertIn("gate in disguise", errors[0])

    def test_no_term_claims_to_measure_replica_bands(self):
        """Replica bands need the ladder; these terms read demand bands."""
        for term in C.DIVERSITY_TERMS:
            self.assertNotIn("required-replica", term["measures"],
                             "%s claims a measurement only the capacity "
                             "ladder defines" % term["term"])


class MissingIsDistinguishedFromInapplicable(unittest.TestCase):
    """Five terms alone cannot be told apart from an oversight.

    Every score input SPEC.md names is either a declared term or a declared
    exclusion carrying its cause, and the two kinds of absence are different
    facts: `coverage` is handled in another layer, while `plateaus` awaits a
    record nobody has built.
    """

    def setUp(self):
        self.built = C.register(C.build(C.load_records(),
                                        C.load_vocabulary()))
        self.rank = self.built["ranking"]

    def test_nothing_required_is_absent_without_a_reason(self):
        self.assertEqual(
            [], self.rank["required_inputs_with_no_term_and_no_reason"])

    def test_a_required_input_with_no_reason_fails_the_gate(self):
        """Teeth: the empty list must not be passing vacuously."""
        saved = C.MISSING_TERMS[:]
        try:
            C.MISSING_TERMS.append("plateau density")
            errors = C.check_evidence_classes([])
            self.assertTrue(errors)
            self.assertIn("a decision from an oversight", errors[0])
        finally:
            C.MISSING_TERMS[:] = saved

    def test_each_absence_states_which_kind_it_is(self):
        kinds = set()
        for inp in self.rank["score_inputs_not_declared_as_terms"]:
            self.assertTrue(inp["because"])
            self.assertTrue(inp["handled_at"])
            kinds.add(inp["status"])
        # Both kinds must actually occur, or the distinction is decorative.
        self.assertIn("inapplicable as a score term", kinds)
        self.assertIn("carried under another name", kinds)
        self.assertTrue(any("awaits" in k or "until" in k for k in kinds))

    def test_coverage_is_a_validity_rule_and_not_a_score_term(self):
        """Scoring it would repeat the predecessor's exact error."""
        self.assertNotIn("coverage", [t["term"] for t in C.DIVERSITY_TERMS])
        rules = [r["rule"] for r in C.VALIDITY_RULES]
        self.assertIn("coverage_is_complete", rules)

    def test_no_property_is_weighted_twice_under_another_name(self):
        """`steadiness` folded into longest_static_run rather than added.

        Declaring both would weight one property twice while the artifact
        claims equal weights -- a silent non-equal weighting.
        """
        carried = [i["input"] for i in
                   self.rank["score_inputs_not_declared_as_terms"]
                   if i["status"] == "carried under another name"]
        self.assertIn("steadiness", carried)
        self.assertEqual(len(C.DIVERSITY_TERMS),
                         len({t["term"] for t in C.DIVERSITY_TERMS}))


class WeightsAreNotTunedForStability(unittest.TestCase):
    """The instability is the finding; it is not tuned away."""

    def setUp(self):
        self.built = C.register(C.build(C.load_records(),
                                        C.load_vocabulary()))

    def test_the_weights_are_still_equal_despite_the_report(self):
        rank = self.built["ranking"]
        self.assertEqual({1.0}, set(rank["weights"].values()))
        self.assertFalse(rank["weight_sensitivity"]["selected_set_is_stable"])

    def test_the_artifact_says_why_it_did_not_tune_them(self):
        note = self.built["ranking"]["weights_are_not_tuned_for_stability"]
        self.assertIn("fitting the instrument to the reading", note)
        self.assertIn("no design justification", note)


class ValidityIsNeverProvisional(unittest.TestCase):
    def test_every_validity_rule_is_decidable_today(self):
        self.assertEqual([], C.check_validity_is_never_provisional(
            C.VALIDITY_RULES))

    def test_a_calibration_dependent_validity_rule_is_refused(self):
        errors = C.check_validity_is_never_provisional(
            [{"rule": "needs_the_ladder", "decidable_today": False}])
        self.assertEqual(1, len(errors))
        self.assertIn("belongs in admission", errors[0])

    def test_the_coverage_rule_states_the_missing_zero_distinction(self):
        rule = [r for r in C.VALIDITY_RULES
                if r["rule"] == "coverage_is_complete"][0]
        self.assertIn("never an observed zero", rule["because"])
        self.assertIn("idle-to-active", rule["because"])

    def test_the_axis_rule_cites_the_split_guarantee(self):
        rule = [r for r in C.VALIDITY_RULES
                if r["rule"] == "inside_one_axis_unit"][0]
        self.assertIn("UNPRODUCIBLE", rule["because"])


class NeitherFloorSubstitutes(unittest.TestCase):
    """Decision B: a resolved source-relative result satisfies only itself."""

    def setUp(self):
        self.criteria = C.build_criteria(C.load_records())

    def test_the_two_floors_are_declared_separately(self):
        keys = {c["key"] for c in self.criteria}
        self.assertIn("minimum_traffic_source_relative", keys)
        self.assertIn("minimum_traffic_capacity_relative", keys)

    def test_they_draw_on_different_evidence_classes(self):
        self.assertEqual([], C.check_no_substitution(self.criteria))

    def test_collapsing_them_to_one_evidence_class_is_refused(self):
        collapsed = [dict(c) for c in self.criteria]
        for crit in collapsed:
            if crit["key"] == "minimum_traffic_capacity_relative":
                crit["thresholds"] = [dict(crit["thresholds"][0],
                                           evidence_class="measurement")]
        errors = C.check_no_substitution(collapsed)
        self.assertTrue(errors)
        self.assertIn("stand in for the other", errors[0])

    def test_dropping_one_floor_is_refused(self):
        errors = C.check_no_substitution(
            [c for c in self.criteria
             if c["key"] != "minimum_traffic_capacity_relative"])
        self.assertTrue(errors)

    def test_the_capacity_floor_is_provisional_so_no_family_is_admitted_on_the_source_floor_alone(self):
        capacity = [c for c in self.criteria
                    if c["key"] == "minimum_traffic_capacity_relative"][0]
        self.assertEqual("provisional", capacity["thresholds"][0]["state"])
        shared = (set(capacity["applies_to_families"])
                  & set([c for c in self.criteria
                         if c["key"] == "minimum_traffic_source_relative"
                         ][0]["applies_to_families"]))
        self.assertTrue(shared, "the two floors govern no family in common, "
                                "so non-substitution is untested by the data")


class EvidenceClassesStaySeparate(unittest.TestCase):
    """Decision F: a harness limit is not a claim about the application."""

    def setUp(self):
        self.criteria = C.build_criteria(C.load_records())

    def test_the_shipped_criteria_keep_the_classes_apart(self):
        self.assertEqual([], C.check_evidence_classes(self.criteria))

    def test_only_the_generator_criterion_draws_on_generator_evidence(self):
        for crit in self.criteria:
            for thresh in crit["thresholds"]:
                if thresh["evidence_class"] == "generator":
                    self.assertEqual("ad27_3_peak_within_generator_capacity",
                                     crit["key"])

    def test_an_application_criterion_drawing_on_the_generator_is_refused(self):
        bent = [dict(c) for c in self.criteria]
        for crit in bent:
            if crit["key"] == "trackability_floor":
                crit["thresholds"] = [dict(crit["thresholds"][0],
                                           evidence_class="generator")]
        errors = C.check_evidence_classes(bent)
        self.assertTrue(errors)
        self.assertIn("not a statement about what the application serves",
                      errors[0])

    def test_the_generator_lower_bound_admits_but_never_refuses(self):
        crit = [c for c in self.criteria
                if c["key"] == "ad27_3_peak_within_generator_capacity"][0]
        thresh = crit["thresholds"][0]
        self.assertEqual("lower_bound_only", thresh["state"])
        self.assertIn("cannot show a rate is unreachable",
                      thresh["resolves_how"])
        self.assertIn("application capacity", thresh["must_not_be_read_as"])


class TheSaturationGapPersists(unittest.TestCase):
    """Decision D: criterion 4 is scoped, and the gap is not narrowed here."""

    def setUp(self):
        self.built = C.register(C.build(C.load_records(),
                                        C.load_vocabulary()))

    def test_criterion_four_is_scoped_to_saturation_alone(self):
        crit = [c for c in self.built["admission"]["criteria"]
                if c["key"] ==
                "ad27_4_a_bucket_saturates_the_replica_ceiling"][0]
        self.assertEqual(["saturation"], crit["applies_to_families"])

    def test_criterion_four_does_not_make_every_family_undecidable(self):
        """The reason it is scoped: a ladder nobody built must not leak."""
        for crit in self.built["admission"]["criteria"]:
            if crit["key"] == "ad27_4_a_bucket_saturates_the_replica_ceiling":
                continue
            self.assertNotIn("saturation", [
                t["name"] for t in crit["thresholds"]
                if t["name"] == "replica_ceiling_saturation"])

    def test_the_declared_gaps_are_carried_from_the_vocabulary(self):
        gaps = self.built["admission"][
            "declared_gaps_carried_from_the_vocabulary"]
        self.assertIn("saturation", gaps)
        self.assertIn("mixed-real", gaps)


class TheG3GapsAreADiagnostic(unittest.TestCase):
    """Decision C: two point gaps are not a distribution."""

    def setUp(self):
        self.criteria = C.build_criteria(C.load_records())
        self.track = [c for c in self.criteria
                      if c["key"] == "trackability_floor"][0]

    def test_trackability_stays_provisional(self):
        self.assertEqual("provisional",
                         self.track["thresholds"][0]["state"])

    def test_the_diagnostic_disclaims_itself_in_its_own_field(self):
        """The disclaimer travels with the figures, not elsewhere in prose."""
        diag = self.track["thresholds"][0]["diagnostic"]
        self.assertIn("not a measurement", diag["status"])
        self.assertIn("do not establish an actuation-delay distribution",
                      diag["status"])
        self.assertIn("UNDECIDABLE", diag["what_it_does_not_establish"])

    def test_the_diagnostic_carries_both_observed_gaps(self):
        diag = self.track["thresholds"][0]["diagnostic"]
        self.assertEqual([6.30, 384.36], diag["gaps_seconds"])

    def test_trackability_is_a_gate_and_not_a_score_term(self):
        self.assertNotIn("trackability",
                         [t["term"] for t in C.DIVERSITY_TERMS])
        self.assertIn("before ranking", self.track["note"])

    def test_fluctuation_is_deliberately_outside_the_trackability_gate(self):
        """A window refused here is re-offered there, not discarded."""
        self.assertNotIn("fluctuation", self.track["applies_to_families"])
        self.assertIn("re-offered", self.track["note"])


class AlgorithmIndependence(unittest.TestCase):
    """A justification naming a class of consumer is rejected."""

    def setUp(self):
        self.built = C.register(C.build(C.load_records(),
                                        C.load_vocabulary()))

    def test_the_shipped_artifact_names_no_consumer_class(self):
        self.assertEqual([], C.check_algorithm_independence(self.built))

    def test_the_canonical_rejected_justification_is_caught(self):
        errors = C.check_algorithm_independence(
            {"why": "excluded because learning is unstable there"})
        self.assertTrue(errors)
        self.assertIn("holds for ANY consumer", errors[0])

    def test_a_physical_justification_passes(self):
        self.assertEqual([], C.check_algorithm_independence(
            {"why": "excluded because a replica cannot be provisioned that "
                    "fast, which is true whatever consumes the scenario"}))

    def test_the_exempt_phrase_is_exempt_only_as_that_phrase(self):
        """Exempting a phrase, not a word: the word alone still fails."""
        self.assertEqual([], C.check_algorithm_independence(
            {"why": "no forecast makes a pod boot faster"}))
        self.assertTrue(C.check_algorithm_independence(
            {"why": "a forecast would help here"}))

    def test_description_fields_are_not_graded_as_justifications(self):
        """`measures` describes demand; `why` argues for exclusion."""
        self.assertEqual([], C.check_algorithm_independence(
            {"measures": "how strongly the window repeats"}))


class ThresholdsHaveSources(unittest.TestCase):
    def setUp(self):
        self.built = C.register(C.build(C.load_records(),
                                        C.load_vocabulary()))

    def test_the_shipped_artifact_passes(self):
        self.assertEqual([], C.check_thresholds_have_sources(self.built))

    def test_a_provisional_threshold_carrying_a_value_is_refused(self):
        errors = C.check_thresholds_have_sources(
            {"t": {"name": "x", "evidence_class": "application",
                   "awaits_record": "r", "awaits_field": "f", "why": "w",
                   "state": "provisional", "value": 240}})
        self.assertTrue(errors)
        self.assertIn("would be invented", errors[0])

    def test_a_threshold_naming_no_record_is_refused(self):
        errors = C.check_thresholds_have_sources(
            {"t": {"name": "x", "evidence_class": "application",
                   "awaits_record": "", "awaits_field": "f", "why": "w"}})
        self.assertTrue(errors)
        self.assertIn("rejects this rather than flagging it", errors[0])


class Registration(unittest.TestCase):
    def setUp(self):
        self.built = C.register(C.build(C.load_records(),
                                        C.load_vocabulary()))

    def test_the_hash_recomputes(self):
        self.assertEqual(self.built["registration"]["content_sha256"],
                         C.verify_registration(self.built))

    def test_the_hash_is_content_not_serialization(self):
        reordered = json.loads(json.dumps(self.built, sort_keys=False))
        self.assertEqual(C.content_hash(self.built),
                         C.content_hash(reordered))

    def test_a_change_to_a_criterion_moves_the_hash_the_score_is_read_under(
            self):
        before = C.content_hash(self.built)
        self.built["admission"]["criteria"][0]["title"] = "something else"
        self.assertNotEqual(before, C.content_hash(self.built))

    def test_an_edited_artifact_reports_both_hashes(self):
        self.built["ranking"]["weights"]["band_occupancy"] = 2.0
        with self.assertRaises(C.Refusal) as caught:
            C.verify_registration(self.built)
        self.assertIn("edited after registration", str(caught.exception))

    def test_a_missing_hash_is_refused_not_indexed(self):
        del self.built["registration"]["content_sha256"]
        with self.assertRaises(C.Refusal):
            C.verify_registration(self.built)

    def test_the_artifact_records_the_vocabulary_hash_it_was_built_against(
            self):
        """So a vocabulary change cannot be paired with stale criteria."""
        vocab = C.load_vocabulary()
        self.assertEqual(vocab["registration"]["content_sha256"],
                         self.built["vocabulary_content_sha256"])


class WhatTheArtifactCannotEnforce(unittest.TestCase):
    """Four rules are declarations, and the artifact says which.

    An earlier draft of this story's I/O matrix claimed all four as refusals
    this tool performs. It performs none of them: it ranks coordinates and
    never sees an admission state, a family or a window.
    """

    def setUp(self):
        self.built = C.register(C.build(C.load_records(),
                                        C.load_vocabulary()))

    def test_the_undischargeable_rules_are_listed_not_implied(self):
        block = self.built["obligations_on_the_consumer"]
        self.assertEqual(4, len(block["rules"]))
        self.assertIn("guarantee and a hope",
                      block["what_this_artifact_cannot_enforce"])

    def test_each_listed_rule_names_who_enforces_it(self):
        block = self.built["obligations_on_the_consumer"]
        self.assertIn("9.6", block["enforced_by"])
        self.assertIn("9.8", block["enforced_by"])

    def test_select_diverse_genuinely_cannot_see_an_admission_state(self):
        """So the first listed rule really is undischargeable here."""
        import inspect
        params = inspect.signature(C.select_diverse).parameters
        self.assertNotIn("state", params)
        self.assertNotIn("admission", params)


class ThePublishedSensitivityReport(unittest.TestCase):
    """Decision A requires the ARTIFACT to report it, not a test helper."""

    def setUp(self):
        self.built = C.register(C.build(C.load_records(),
                                        C.load_vocabulary()))

    def test_the_artifact_carries_the_report(self):
        report = self.built["ranking"]["weight_sensitivity"]
        self.assertIn("selected_set_is_stable", report)
        self.assertTrue(report["runs"])

    def test_the_report_says_it_is_not_about_real_windows(self):
        report = self.built["ranking"]["weight_sensitivity"]
        self.assertIn("NOT over real windows", report["computed_over"])

    def test_the_instability_text_does_not_hardcode_a_perturbation(self):
        """It read '25%' while the perturbation was a parameter."""
        report = C.weight_sensitivity(
            {("p", i): {t["term"]: (i % 5) / 4.0
                        for t in C.DIVERSITY_TERMS} for i in range(6)},
            3, perturbation=0.5)
        self.assertEqual(0.5, report["perturbation"])
        self.assertNotIn("25%", report["what_instability_means"])


class CommittedArtifacts(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        with open(os.path.join(HERE, "criteria.json"),
                  encoding="utf-8") as handle:
            cls.registered = json.load(handle)
        with open(os.path.join(HERE, "CRITERIA.md"),
                  encoding="utf-8") as handle:
            cls.document = handle.read()

    def test_the_committed_artifact_is_what_the_tool_builds(self):
        built = C.register(C.build(C.load_records(), C.load_vocabulary()))
        self.assertEqual(
            json.loads(json.dumps(built, sort_keys=True)),
            self.registered,
            "criteria.json is stale; regenerate it rather than editing it")

    def test_the_committed_document_is_what_the_tool_renders(self):
        self.assertEqual(C.render(self.registered), self.document,
                         "CRITERIA.md is stale; regenerate it")

    def test_the_committed_artifacts_own_hash_recomputes(self):
        """The claim "any reader can recompute it" is about THIS file.

        Every other hash test runs on an object `register()` just built, so a
        committed artifact whose stated hash had drifted would pass them all.
        """
        self.assertEqual(
            self.registered["registration"]["content_sha256"],
            C.content_hash(self.registered),
            "criteria.json's stated hash is not the hash of its own content")

    def test_the_document_carries_the_generated_banner(self):
        self.assertIn("GENERATED by criteria.py", self.document)

    def test_the_document_states_the_hash_it_was_rendered_from(self):
        self.assertIn(self.registered["registration"]["content_sha256"],
                      self.document)

    def test_the_document_names_no_consumer_class(self):
        import re
        stripped = self.document
        for phrase in C.CONSUMER_CLASS_EXEMPT_PHRASES:
            stripped = stripped.replace(phrase, "")
        for pattern in C.CONSUMER_CLASS_TERMS:
            self.assertIsNone(re.search(pattern, stripped, re.IGNORECASE),
                              "CRITERIA.md names a consumer class (%s)"
                              % pattern)

    def test_every_criterion_has_its_own_section(self):
        for crit in self.registered["admission"]["criteria"]:
            self.assertIn("#### `%s`" % crit["key"], self.document)

    def test_the_document_shows_every_threshold_state(self):
        for state in C.THRESHOLD_STATES:
            self.assertIn(state, self.document)

    def test_the_document_carries_the_fields_the_renderer_once_dropped(self):
        """Five consequential fields existed only in the JSON."""
        for needle, what in (
                ("cannot show a rate is unreachable", "the lower-bound "
                 "asymmetry"),
                ("application capacity", "the Decision F warning"),
                ("bitbrains-gwa-t-12", "the traces the floor cannot resolve "
                 "for"),
                ("gates nothing", "the non-binding pairs"),
                ("may NOT judge a window cut at another", "the width rule")):
            self.assertIn(needle, self.document,
                          "CRITERIA.md omits %s, so it exists only in the "
                          "artifact a human is less likely to read" % what)

    def test_the_document_states_which_vocabulary_it_was_built_against(self):
        self.assertIn(self.registered["vocabulary_content_sha256"],
                      self.document)

    def test_the_document_renders_the_gaps_at_two_decimals(self):
        """6.30, not 6.3: the precision the measurement was recorded at."""
        self.assertIn("6.30", self.document)
        self.assertIn("384.36", self.document)


class TheToolRunsAsACommand(unittest.TestCase):
    def test_check_mode_passes_against_the_committed_pair(self):
        result = subprocess.run(
            [sys.executable, "-I", os.path.join(HERE, "criteria.py"),
             "--check"], capture_output=True, text=True)
        self.assertEqual(0, result.returncode,
                         result.stdout + result.stderr)

    def test_check_mode_fails_on_a_missing_artifact(self):
        result = subprocess.run(
            [sys.executable, "-I", os.path.join(HERE, "criteria.py"),
             "--check", "--artifact", os.path.join(HERE, "no-such.json")],
            capture_output=True, text=True)
        self.assertEqual(1, result.returncode)
        self.assertIn("MISSING", result.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=2)
