#!/usr/bin/env python3
"""The classification half of check-profiles -- the ten families' boundaries.

stdlib unittest only, by project convention: `make verify` runs this beside
the nine sibling suites with no third-party imports available.

What this suite grades, and why each case is the shape it is:

  * **The fit is RECOMPUTED, never asserted.** Every figure the declaration
    publishes -- each boundary, each gap, each leave-one-out result -- is
    recomputed here from the committed candidate records by an independent
    walk over them, and compared. A case that asserted `15.445783` would pass
    against a tool that had stopped reading the records at all.
  * **Which guard refused is proved, not inferred.** `periodic`'s strength
    clause is declined at both widths; a case that only checked "declined"
    would pass if the cut had been declined for the wrong reason, or if the
    guard refused everything. So the extreme-index guard is proved to be what
    refused it by a synthetic distribution whose largest gap is NOT at an
    extreme index and which does fit, and by a second whose break is at the
    top index and does not.
  * **The declared paths are resolved, not merely refused when unknown.** The
    epic records two stories that shipped a declared path resolving in no
    committed record, each because the tool refused *unknown* paths while
    nothing asserted the *declared* ones were known. Every path every clause
    declares is asserted to resolve in a committed characterization record
    AND in a measured window block.
  * **Every refusal key is proved raised.** A module-level teardown fails if
    a declared key was never raised by any case, or a case raised a key the
    tool does not declare.
  * **The guards' and the checks' teeth are proved by making them bite.** The
    unsourced-number check is exercised in three directions, including a
    number nested inside an exempt container and an exemption that covers
    nothing -- the two holes the split declaration shipped and had to close.

Figures quoted in a docstring here are the ones the case recomputes; none is
compared against a literal copied from the spec.
"""

import copy
import io
import json
import os
import re
import sys
import tempfile
import unittest
from unittest import mock

HERE = os.path.dirname(os.path.abspath(__file__))
BENCHMARK = os.path.dirname(HERE)
MAKEFILE = os.path.join(BENCHMARK, "Makefile")
README = os.path.join(HERE, "README.md")
# The calibration spec this epic CONSUMES records from. Used to grade the
# ownership assignments against the real story list rather than against a
# string that merely looks like one.
CALIBRATION_STORIES = os.path.join(
    os.path.dirname(BENCHMARK), "_bmad-output", "specs",
    "spec-calibration-records", "stories.yaml")
sys.path.insert(0, HERE)

import classification                             # noqa: E402
import criteria as criteria_module                # noqa: E402
import generate                                   # noqa: E402
import vocabulary as vocabulary_module            # noqa: E402

RAISED = set()
EXECUTED = set()

# The census's own three outcome keys for an undecidable window, as the
# committed records report them. Named here so the case that asserts the
# records were NOT rewritten fails if one of them disappears, rather than
# quietly asserting less.
CENSUS_OUTCOME_KEYS = {
    "no_threshold_declared",
    "the_vocabulary_declares_no_field",
    "field_absent_from_this_trace_at_every_width",
    "field_absent_from_this_window",
}


def read(path):
    with open(path, encoding="utf-8") as handle:
        return handle.read()


class Case(unittest.TestCase):
    """Records that the case was ATTEMPTED, so a narrowed run is detectable.

    Recorded in `run` rather than `setUp`, for the reason `test_split.py`
    records: a test skipped by decorator never reaches `setUp`, so counting
    there would let a future `skipUnless` quietly drop the module below its
    declared total and disable the refusal-key coverage check on a full run.
    """

    def run(self, result=None):
        EXECUTED.add(self.id())
        return super().run(result)


def tearDownModule():
    """Every declared refusal key must have been raised by some case."""
    declared_here = unittest.defaultTestLoader.loadTestsFromModule(
        sys.modules[__name__]).countTestCases()
    if len(EXECUTED) < declared_here:
        return
    declared = set(classification.REFUSAL_KEYS)
    if declared != RAISED:
        raise AssertionError(
            "declared but never raised: %s; raised but not declared: %s"
            % (sorted(declared - RAISED), sorted(RAISED - declared)))


def refuses(case, call, key):
    """Run `call`, assert it refused with `key`, and record the key."""
    with case.assertRaises(classification.Refusal) as caught:
        call()
    case.assertEqual(key, caught.exception.key,
                     "refused %r, expected %r: %s"
                     % (caught.exception.key, key, caught.exception.message))
    RAISED.add(key)
    return caught.exception


class Committed(object):
    """The committed state, built once -- the build walks 1,449 windows."""

    _state = None

    @classmethod
    def state(cls):
        if cls._state is None:
            vocabulary = classification.load_vocabulary()
            records = criteria_module.load_records()
            extraction = classification.load_extraction_records()
            registered = classification.register(
                classification.build(vocabulary, records, extraction))
            cls._state = {
                "vocabulary": vocabulary,
                "records": records,
                "extraction": extraction,
                "registered": registered,
                "artifact": json.loads(read(classification.ARTIFACT)),
                "document": read(classification.DOCUMENT),
            }
        return cls._state


def run_cli(argv):
    out, err = io.StringIO(), io.StringIO()
    with mock.patch.object(sys, "stdout", out), \
            mock.patch.object(sys, "stderr", err):
        code = classification.main(argv)
    return code, out.getvalue(), err.getvalue()


# ---------------------------------------------------------------------------
# An independent recomputation of the fit, from the committed records
# ---------------------------------------------------------------------------

def independent_sub_range_values(field_path, reducer, width):
    """The sub-range's distribution, walked out of the records by hand.

    Deliberately NOT built with `classification.sub_range_windows`: the point
    is to compare the declaration against a second reading of the same files,
    so a tool that read the wrong windows is caught rather than confirmed.
    """
    sub_range = generate.TUNING_SUB_RANGE
    path = os.path.join(classification.EXTRACTION_DIR,
                        "%s.json" % sub_range["trace_key"])
    record = json.loads(read(path))
    units = set(sub_range["units"])
    stripped = field_path[len("series.{width}."):]
    rows = []
    for candidate in record["candidates"]:
        if candidate.get("measured") is None:
            continue
        if candidate["width"] != width:
            continue
        if candidate["axis_unit"]["index"] not in units:
            continue
        node = candidate["measured"]
        for part in stripped.split("."):
            node = node[part]
        rows.append((reducer(node), candidate["axis_unit"]["index"]))
    return rows


def strongest_tested(lags):
    tested = [row["autocorrelation"] for row in lags if row["tested"]]
    return max(tested)


def largest_gap(values, relative):
    ordered = sorted(values)
    gaps = [(ordered[i + 1] / ordered[i]) if relative
            else (ordered[i + 1] - ordered[i])
            for i in range(len(ordered) - 1)]
    best = max(gaps)
    return best, gaps.index(best), gaps, ordered


def independent_cut(values, relative):
    """The declared cut rule, re-implemented here rather than imported.

    Returns `(boundary, guard)`; exactly one of the two is None. This exists
    so the committed leave-one-out result is graded against a second walk
    instead of against `classification.leave_one_out` -- comparing the tool to
    itself cannot see an error inside it, which is this epic's own recorded
    pitfall.
    """
    if len(values) < 2:
        return None, "a_cut_over_fewer_than_two_values_is_not_a_cut"
    best, index, gaps, ordered = largest_gap(values, relative)
    if gaps.count(best) > 1:
        return None, "tie_between_two_largest_gaps"
    if index == 0 or index == len(gaps) - 1:
        return None, "break_at_an_extreme_index"
    return ordered[index + 1], None


def independent_leave_one_out(rows, relative):
    """Delete each observation, recut, and partition -- by a second walk."""
    values = [value for value, _unit in rows]
    base, guard = independent_cut(values, relative)
    assert guard is None, guard
    reproduce, moved, refused = 0, [], []
    for position, (_value, unit) in enumerate(rows):
        remaining = [v for i, (v, _u) in enumerate(rows) if i != position]
        boundary, why = independent_cut(remaining, relative)
        if why is not None:
            refused.append((unit, why))
        elif boundary == base:
            reproduce += 1
        else:
            moved.append((unit, boundary))
    return base, reproduce, moved, refused


# ---------------------------------------------------------------------------


class Registration(Case):
    """One artifact, one hash, and a document generated from it."""

    def test_the_committed_hash_recomputes(self):
        registered = Committed.state()["artifact"]
        stated, recomputed, ok = classification.verify_registration(registered)
        self.assertTrue(ok, "stated %s, recomputed %s" % (stated, recomputed))

    def test_a_falsified_body_is_refused(self):
        registered = copy.deepcopy(Committed.state()["artifact"])
        registered["families"][0]["name"] = "not-a-family"
        _stated, _recomputed, ok = classification.verify_registration(
            registered)
        self.assertFalse(ok, "a changed body still matched its stated hash")

    def test_a_missing_registration_block_is_refused(self):
        registered = copy.deepcopy(Committed.state()["artifact"])
        del registered["registration"]
        refuses(self, lambda: classification.verify_registration(registered),
                "edited_after_registration")

    def test_a_registration_block_with_no_hash_is_refused(self):
        registered = copy.deepcopy(Committed.state()["artifact"])
        del registered["registration"]["content_sha256"]
        refuses(self, lambda: classification.verify_registration(registered),
                "edited_after_registration")

    def test_the_committed_artifact_is_what_the_tool_builds(self):
        built = json.dumps(Committed.state()["registered"], indent=1,
                           ensure_ascii=False, sort_keys=True) + "\n"
        self.assertEqual(built, read(classification.ARTIFACT),
                         "classification.json is not what the tool builds; "
                         "re-run classification.py")

    def test_the_document_is_what_the_tool_renders(self):
        self.assertEqual(classification.render(Committed.state()["registered"]),
                         Committed.state()["document"],
                         "CLASSIFICATION.md is not what the tool renders; "
                         "re-run classification.py")

    def test_the_document_says_it_is_generated(self):
        self.assertIn("Do not edit by hand", Committed.state()["document"])


class TheTenFamilies(Case):
    """All ten declared, each as a clause set, none of them resolved."""

    def test_the_family_list_is_the_vocabularys(self):
        declared = [family["name"]
                    for family in Committed.state()["artifact"]["families"]]
        self.assertEqual([family["name"]
                          for family in vocabulary_module.FAMILIES], declared,
                         "the clause sets and vocabulary.py's family list "
                         "disagree, in membership or in order")

    def test_all_ten_are_declared(self):
        artifact = Committed.state()["artifact"]
        self.assertEqual(10, artifact["family_count"])
        self.assertEqual(10, len(artifact["families"]))

    def test_a_missing_family_fails_the_build(self):
        clauses = [clause for clause in classification.CLAUSES
                   if clause["family"] != "ramp"]
        state = Committed.state()
        with mock.patch.object(classification, "CLAUSES", clauses):
            refuses(self,
                    lambda: classification.build(state["vocabulary"],
                                                 state["records"],
                                                 state["extraction"]),
                    "the_clause_declaration_is_inconsistent")

    def test_the_headline_counts_are_derived_from_the_clause_blocks(self):
        """Not a hand-written "seven": the first draft said seven and eight
        families carry an `awaits_record` clause. Every count in the sentence
        is recomputed here from the clauses, and the summary rows are
        recomputed too, so a literal typed back in fails."""
        artifact = Committed.state()["artifact"]
        expected = {}
        for family in artifact["families"]:
            for row in family["clauses"]:
                if row["resolves"]:
                    continue
                expected.setdefault(row["resolution"], set()).add(
                    family["name"])
        published = {row["resolution"]: set(row["families"])
                     for row in artifact["reasons_no_family_resolves"]}
        self.assertEqual(expected, published)
        sentence = artifact["how_many_of_the_ten_resolve"]
        for row in artifact["reasons_no_family_resolves"]:
            self.assertEqual(len(row["families"]), row["family_count"],
                             row["resolution"])
            self.assertIn(str(row["family_count"]), sentence,
                          "the sentence does not carry the %s count (%d)"
                          % (row["resolution"], row["family_count"]))
        # And the document carries the same rows, so a reader of either gets
        # one answer.
        document = Committed.state()["document"]
        for row in artifact["reasons_no_family_resolves"]:
            self.assertIn("`%d` \u00d7 `%s`" % (row["family_count"],
                                                row["resolution"]),
                          document, row["resolution"])

    def test_not_one_of_the_ten_resolves(self):
        """The story's headline result, read out of the committed artifact.

        Counted from the clause states AND read out of the artifact's own
        sentence, because a reader who counts rows and a reader who reads the
        sentence must get the same answer.
        """
        artifact = Committed.state()["artifact"]
        resolved = [family["name"] for family in artifact["families"]
                    if family["state"] == "RESOLVED"]
        self.assertEqual([], resolved)
        self.assertEqual(0, artifact["resolved_family_count"])
        self.assertTrue(
            artifact["how_many_of_the_ten_resolve"].startswith("NONE"),
            "the artifact does not say plainly that none of the ten resolves")

    def test_the_document_states_it_plainly_too(self):
        document = Committed.state()["document"]
        self.assertIn("## How many of the ten resolve", document)
        self.assertIn("NONE.", document)

    def test_a_family_with_one_open_clause_is_undecidable(self):
        """Not partly admitted: one open clause and the family is open.

        Proved by the committed artifact's own worst case -- a family whose
        clauses are mostly resolved -- rather than only by families where
        every clause is open, which would pass for a tool that ignored the
        conjunction entirely.
        """
        for family in Committed.state()["artifact"]["families"]:
            resolved = [row["clause"] for row in family["clauses"]
                        if row["resolves"]]
            if not family["unresolved_clauses"]:
                continue
            self.assertEqual("UNDECIDABLE", family["state"],
                             "%s has open clauses %s and is not UNDECIDABLE"
                             % (family["name"], family["unresolved_clauses"]))
        partly = [family["name"]
                  for family in Committed.state()["artifact"]["families"]
                  if family["unresolved_clauses"]
                  and any(row["resolves"] for row in family["clauses"])]
        self.assertTrue(
            partly,
            "no family in the artifact has SOME clauses resolved, so this "
            "case cannot distinguish the conjunction from an all-or-nothing "
            "rule. Keep a family with a mix (today `periodic` and "
            "`idle-to-active` both have one resolved clause)")

    def test_every_family_is_two_sided(self):
        for family in Committed.state()["artifact"]["families"]:
            roles = {row["role"] for row in family["clauses"]}
            self.assertIn(classification.FLOOR, roles, family["name"])
            self.assertIn(classification.EXCLUDES, roles, family["name"])

    def test_a_one_sided_family_fails_the_check(self):
        """The two-sidedness check bites, in BOTH directions.

        `burst` with only its exclusion is the spec's own example -- a rule
        that only excludes busy periods admits one-bucket samples -- and the
        mirror case is a family with only a floor.
        """
        for dropped_role in (classification.FLOOR, classification.EXCLUDES):
            clauses = [clause for clause in classification.CLAUSES
                       if not (clause["family"] == "burst"
                               and clause["role"] == dropped_role)]
            errors = classification.check_two_sided(clauses)
            self.assertTrue(errors, "dropping every %r clause of burst left "
                                    "the check silent" % dropped_role)
            self.assertIn("burst", errors[0])

    def test_the_two_declared_gaps_are_the_vocabularys_own(self):
        artifact = Committed.state()["artifact"]
        gaps = [family["name"] for family in artifact["families"]
                if all(row["resolution"] == "declared_gap"
                       for row in family["clauses"])]
        self.assertEqual(["saturation", "mixed-real"], gaps)
        for family in artifact["families"]:
            if family["name"] not in gaps:
                continue
            self.assertIsNone(family["field"],
                              "%s is a declared gap and names a field"
                              % family["name"])
            for row in family["clauses"]:
                self.assertIsNone(row["reads"])
                self.assertIn("needs", row["declared_gap"])

    def test_the_declared_gaps_are_still_two_sided(self):
        """`vocabulary.json` states both of their sides; neither is dropped."""
        for name in ("saturation", "mixed-real"):
            family = next(f for f in Committed.state()["artifact"]["families"]
                          if f["name"] == name)
            self.assertEqual(
                {classification.FLOOR, classification.EXCLUDES},
                {row["role"] for row in family["clauses"]}, name)


class DeclaredPaths(Case):
    """Every path a clause declares resolves -- asserted, not assumed."""

    def test_every_clause_path_is_one_the_vocabulary_declares(self):
        declared = classification.declared_paths(Committed.state()["vocabulary"])
        for clause in classification.CLAUSES:
            if clause["reads"] is None:
                continue
            self.assertIn(clause["reads"], declared,
                          "%s.%s reads a path vocabulary.json declares for no "
                          "family" % (clause["family"], clause["clause"]))

    def test_a_path_outside_the_vocabulary_is_refused(self):
        state = Committed.state()
        clause = dict(next(c for c in classification.CLAUSES
                           if c["family"] == "ramp"))
        clause["reads"] = "series.{width}.invented.statistic"
        refuses(self,
                lambda: classification.clause_block(
                    clause, state["vocabulary"], state["records"],
                    classification.declared_paths(state["vocabulary"]), {}),
                "clause_reads_a_field_the_vocabulary_does_not_declare")

    def test_every_declared_path_resolves_in_a_committed_record(self):
        """The epic's own pitfall, closed by assertion rather than by refusal.

        Two stories shipped a declared path that resolved in no committed
        record, because each tool refused UNKNOWN paths while nothing
        asserted the DECLARED ones were known.
        """
        records = Committed.state()["records"]
        for clause in classification.CLAUSES:
            if clause["reads"] is None:
                continue
            found = classification.resolve_declared_path(clause["reads"],
                                                         records)
            self.assertTrue(found, clause["reads"])

    def test_every_declared_path_resolves_in_a_measured_window_block(self):
        """A characterization record is not a window. Both are asserted.

        The paths a clause compares a WINDOW against are read out of a
        candidate's `measured` block, which is one width's series with no
        `series.{width}.` prefix, so resolving in the whole-trace record does
        not show the window path resolves.
        """
        extraction = Committed.state()["extraction"]
        windows = [candidate["measured"]
                   for record in extraction.values()
                   for candidate in record["candidates"]
                   if candidate.get("measured") is not None]
        self.assertTrue(windows, "the census committed no measured window")
        for clause in classification.CLAUSES:
            if clause["reads"] is None:
                continue
            path = classification.measured_path(clause["reads"])
            resolved = [w for w in windows
                        if criteria_module.usable(
                            criteria_module.dig(w, path))]
            self.assertTrue(
                resolved,
                "%s.%s reads %r and it resolves in none of the %d committed "
                "measured window blocks"
                % (clause["family"], clause["clause"], path, len(windows)))

    def test_a_path_that_resolves_nowhere_is_refused(self):
        records = Committed.state()["records"]
        refuses(self,
                lambda: classification.resolve_declared_path(
                    "series.{width}.peak_shape.not_a_measured_statistic",
                    records),
                "field_resolves_in_no_committed_record")

    def test_a_path_without_the_series_prefix_is_refused(self):
        refuses(self,
                lambda: classification.measured_path("peak_shape.peak_over_p99"),
                "clause_reads_a_field_the_vocabulary_does_not_declare")

    def test_the_artifact_publishes_where_each_path_resolves(self):
        for family in Committed.state()["artifact"]["families"]:
            for row in family["clauses"]:
                if row["reads"] is None:
                    continue
                self.assertTrue(row["resolves_in"],
                                "%s.%s publishes no resolution"
                                % (family["name"], row["clause"]))
                for entry in row["resolves_in"]:
                    self.assertIn("trace_key", entry)
                    self.assertIn("resolved_as", entry)


class TheCutRule(Case):
    """Decision B's derived cut, against hand-computed distributions."""

    def test_the_cut_is_the_smallest_value_above_the_largest_gap(self):
        """Hand-computed: gaps 1, 1, 8, 1 -- the break is at index 2."""
        rows = [(1.0, "a"), (2.0, "b"), (3.0, "c"), (11.0, "d"), (12.0, "e")]
        cut = classification.derived_cut(rows, "bounded_correlation")
        self.assertTrue(cut["fitted"])
        self.assertEqual(8.0, cut["largest_gap"])
        self.assertEqual(2, cut["at_index"])
        self.assertEqual(11.0, cut["boundary"])
        self.assertEqual(2, cut["admits"])

    def test_the_scale_decides_which_gap_wins(self):
        """The case that discriminates relative from absolute.

        Over 1, 2, 20, 100, 101 the absolute gaps are 1, 18, 80, 1 -- largest
        at index 2, boundary 100 -- and the relative gaps are 2, 10, 5, 1.01
        -- largest at index 1, boundary 20. Both breaks are interior, so the
        two rules name two DIFFERENT boundaries over one distribution and a
        tool that applied either everywhere fails one of these. The direction
        is not incidental: a relative gap favours the low end of a
        distribution and an absolute one the high end, which is why the scale
        has to come from the statistic rather than from the case.
        """
        rows = [(1.0, "a"), (2.0, "b"), (20.0, "c"), (100.0, "d"),
                (101.0, "e")]
        absolute = classification.derived_cut(rows, "bounded_correlation")
        relative = classification.derived_cut(rows, "ratio_unbounded_above")
        self.assertEqual(2, absolute["at_index"])
        self.assertEqual(100.0, absolute["boundary"])
        self.assertEqual(1, relative["at_index"])
        self.assertEqual(20.0, relative["boundary"])
        self.assertEqual("absolutely", absolute["gap_measured"])
        self.assertEqual("relatively", relative["gap_measured"])

    def test_a_tie_between_two_largest_gaps_is_declined(self):
        """Refused rather than broken: the rule would name two boundaries."""
        rows = [(1.0, "a"), (2.0, "b"), (10.0, "c"), (11.0, "d"), (19.0, "e")]
        cut = classification.derived_cut(rows, "bounded_correlation")
        self.assertFalse(cut["fitted"])
        self.assertEqual("tie_between_two_largest_gaps",
                         cut["declined"]["guard"])
        self.assertIsNone(cut["at_index"])
        self.assertNotIn("boundary", cut)

    def test_a_break_at_the_lowest_index_is_declined(self):
        rows = [(0.0, "a"), (9.0, "b"), (10.0, "c"), (11.0, "d")]
        cut = classification.derived_cut(rows, "bounded_correlation")
        self.assertFalse(cut["fitted"])
        self.assertEqual("break_at_an_extreme_index", cut["declined"]["guard"])
        self.assertIn("lowest", cut["declined"]["why"])

    def test_a_break_at_the_highest_index_is_declined(self):
        rows = [(1.0, "a"), (2.0, "b"), (3.0, "c"), (30.0, "d")]
        cut = classification.derived_cut(rows, "bounded_correlation")
        self.assertFalse(cut["fitted"])
        self.assertEqual("break_at_an_extreme_index", cut["declined"]["guard"])
        self.assertIn("highest", cut["declined"]["why"])

    def test_an_interior_break_one_step_in_does_fit(self):
        """The guard excludes an EXTREME index, not a near-extreme one.

        The pair that proves the guard is a guard and not a blanket refusal:
        move the same break one position inward and the fit resolves. This is
        the case the acceptance criterion asks for -- a synthetic
        distribution whose break is not extreme and does fit.
        """
        rows = [(1.0, "a"), (2.0, "b"), (20.0, "c"), (21.0, "d")]
        cut = classification.derived_cut(rows, "bounded_correlation")
        self.assertTrue(cut["fitted"],
                        "a break at index 1 of 3 was declined, so the guard is "
                        "refusing more than an extreme index")
        self.assertEqual(1, cut["at_index"])
        self.assertEqual(20.0, cut["boundary"])

    def test_the_margin_is_the_largest_gap_over_the_next(self):
        rows = [(1.0, "a"), (2.0, "b"), (12.0, "c"), (17.0, "d")]
        cut = classification.derived_cut(rows, "bounded_correlation")
        self.assertEqual(10.0, cut["largest_gap"])
        self.assertEqual(5.0, cut["next_largest_gap"])
        self.assertEqual(2.0, cut["margin_over_the_next_largest"])

    def test_the_admitting_side_follows_the_clauses_own_relation(self):
        """Both fitted clauses are floors, so a hardcoded `>=` published the
        right count today and would invert it for the first `<=` clause --
        inside the very sentence used to withhold or grant adoption."""
        rows = [(1.0, "a"), (2.0, "b"), (20.0, "c"), (100.0, "d"),
                (101.0, "e")]
        floor = classification.derived_cut(rows, "bounded_correlation",
                                           admits_when=">=")
        ceiling = classification.derived_cut(rows, "bounded_correlation",
                                             admits_when="<=")
        self.assertEqual(floor["boundary"], ceiling["boundary"])
        self.assertEqual(">=", floor["admits_when"])
        self.assertEqual("<=", ceiling["admits_when"])
        # 100 and 101 are at or above; 1, 2, 20 and 100 are at or below.
        self.assertEqual(2, floor["admits"])
        self.assertEqual(4, ceiling["admits"])
        stability = classification.leave_one_out(
            rows, "bounded_correlation", admits_when="<=")
        self.assertEqual("<=", stability["which_side_that_is"])
        self.assertEqual(4, stability["windows_on_the_admitting_side"])

    def test_an_unbounded_margin_is_published_as_such(self):
        """A next-largest gap of exactly zero is not "no next gap".

        `if next_largest else None` rendered it as "stands no times above the
        next", which reads as a cut with no margin when it has the largest
        margin there is. Repeated values make it reachable: gaps 0, 0, 8, 0
        over 1, 1, 1, 9, 9 -- an interior break whose every other gap is zero.
        """
        cut = classification.derived_cut(
            [(1.0, "a"), (1.0, "b"), (1.0, "c"), (9.0, "d"), (9.0, "e")],
            "bounded_correlation")
        self.assertTrue(cut["fitted"], cut)
        self.assertEqual(9.0, cut["boundary"])
        self.assertEqual(0.0, cut["next_largest_gap"])
        self.assertEqual("unbounded", cut["margin_over_the_next_largest"])

    def test_a_cut_over_fewer_than_two_values_is_refused(self):
        refuses(self,
                lambda: classification.derived_cut([(1.0, "a")],
                                                   "bounded_correlation"),
                "a_cut_over_fewer_than_two_values_is_not_a_cut")

    def test_a_relative_gap_across_zero_is_refused(self):
        """A ratio statistic is bounded below by one; a zero is malformed."""
        refuses(self,
                lambda: classification.derived_cut(
                    [(0.0, "a"), (1.0, "b"), (2.0, "c"), (9.0, "d")],
                    "ratio_unbounded_above"),
                "a_relative_gap_needs_a_positive_lower_value")

    def test_an_absolute_gap_across_zero_is_fine(self):
        """The refusal is a property of the SCALE, not of the value.

        Paired with the case above so the refusal cannot be a blanket one: an
        autocorrelation of zero is a measurement, and the committed sub-range
        carries values near it.
        """
        cut = classification.derived_cut(
            [(0.0, "a"), (0.1, "b"), (0.5, "c"), (0.6, "d")],
            "bounded_correlation")
        self.assertEqual("absolutely", cut["gap_measured"])
        self.assertEqual(1, cut["at_index"])


class LeaveOneOut(Case):
    """The stability result, against hand-computed deletions."""

    def test_deletions_are_partitioned_three_ways(self):
        """Hand-computed over 1, 2, 3, 20, 21, 22.

        The base cut breaks at index 2 (gap 17) and the boundary is 20.
        Deleting 1, 2, 21 or 22 leaves an interior break at the same gap, so
        four reproduce it. Deleting 3 moves the break to 2 -> 20, whose gap of
        18 is now at index 1 of 4 and still interior, so the boundary stays
        20 -- also a reproduction. Deleting 20 leaves 1, 2, 3, 21, 22 whose
        largest gap 3 -> 21 is at index 2 of 4, still interior, boundary 21:
        that one MOVES. Five reproduce, one moves, none refuses.
        """
        rows = [(1.0, 1), (2.0, 2), (3.0, 3), (20.0, 20), (21.0, 21),
                (22.0, 22)]
        result = classification.leave_one_out(rows, "bounded_correlation")
        self.assertEqual(6, result["deletions"])
        self.assertEqual(5, result["reproduce_the_boundary"])
        self.assertEqual([{"dropped": 20, "boundary": 21.0,
                           "relative_change": 0.05}],
                         result["move_the_boundary"])
        self.assertEqual([], result["leave_the_fit_refused"])
        self.assertEqual(3, result["windows_on_the_admitting_side"])

    def test_a_deletion_that_leaves_the_break_extreme_is_reported_refused(self):
        """Hand-computed over 1, 2, 20, 21: the base breaks at index 1.

        Four values give three gaps and exactly one interior position. Delete
        any one of them and three values remain, whose two gaps are both at an
        extreme index -- so every deletion leaves the fit refused and none
        reproduces or moves the boundary. A cut resting on the minimum number
        of observations the guard admits is refused by every deletion, which
        is the clearest form of the evidence the committed `burst` fit shows
        in a weaker form.
        """
        rows = [(1.0, 1), (2.0, 2), (20.0, 20), (21.0, 21)]
        result = classification.leave_one_out(rows, "bounded_correlation")
        refused = sorted(row["dropped"]
                         for row in result["leave_the_fit_refused"])
        self.assertEqual([1, 2, 20, 21], refused)
        self.assertEqual(0, result["reproduce_the_boundary"])
        self.assertEqual([], result["move_the_boundary"])
        for row in result["leave_the_fit_refused"]:
            self.assertEqual("break_at_an_extreme_index", row["guard"])

    def test_a_move_off_a_zero_boundary_reports_an_absolute_change(self):
        """Dividing by the base boundary raised `ZeroDivisionError`.

        A measured zero is a measurement on a bounded statistic, and the
        committed records carry negative autocorrelations, so a boundary of
        exactly zero is reachable rather than hypothetical.
        """
        rows = [(-5.0, 1), (-4.0, 2), (0.0, 3), (0.5, 4), (1.0, 5)]
        # Gaps 1, 4, 0.5, 0.5: the largest is interior and the boundary is
        # ordered[2], which is exactly 0.
        base = classification.derived_cut(rows, "bounded_correlation")
        self.assertEqual(0.0, base["boundary"])
        stability = classification.leave_one_out(rows, "bounded_correlation")
        moves = stability["move_the_boundary"]
        self.assertTrue(moves, stability)
        for move in moves:
            self.assertNotIn("relative_change", move)
            self.assertEqual(move["boundary"], move["absolute_change"])
            self.assertIn("undefined", move["no_relative_change_because"])

    def test_a_declined_fit_has_no_stability_result(self):
        refuses(self,
                lambda: classification.leave_one_out(
                    [(0.0, 1), (9.0, 2), (10.0, 3), (11.0, 4)],
                    "bounded_correlation"),
                "a_declined_fit_has_no_stability_result")


class Reducers(Case):
    """How a clause reads its statistic out of a measured block."""

    def test_an_untested_lag_is_not_read_as_a_zero(self):
        """A recorded refusal is never a measurement.

        The committed records carry `tested: false` rows with a reason, and a
        reducer that took `autocorrelation` off them -- or substituted 0 --
        would put the bottom of the scale into the distribution a cut is drawn
        over. Here the only tested lag is the weaker one, so a reducer
        ignoring `tested` would return the larger figure.
        """
        reduce = classification.REDUCERS[
            "strongest_tested_autocorrelation"]["function"]
        lags = [{"lag_buckets": 3600, "period_seconds": 3600, "tested": True,
                 "autocorrelation": 0.25},
                {"lag_buckets": 86400, "period_seconds": 86400,
                 "tested": False, "autocorrelation": 0.95,
                 "not_tested_because": "does not fit in half the series"}]
        self.assertEqual(0.25, reduce(lags))

    def test_no_tested_lag_reduces_to_none_rather_than_zero(self):
        reduce = classification.REDUCERS[
            "strongest_tested_autocorrelation"]["function"]
        self.assertIsNone(reduce([{"tested": False, "autocorrelation": 0.9}]))
        self.assertIsNone(reduce([]))
        self.assertIsNone(reduce(None))

    def test_the_value_reducer_rejects_a_boolean(self):
        reduce = classification.REDUCERS["value"]["function"]
        self.assertEqual(4, reduce(4))
        self.assertIsNone(reduce(True))
        self.assertIsNone(reduce("4"))
        self.assertIsNone(reduce(None))

    def test_every_clause_names_a_declared_reducer(self):
        for clause in classification.CLAUSES:
            if clause["reads"] is None:
                continue
            self.assertIn(clause["reducer"], classification.REDUCERS,
                          "%s.%s" % (clause["family"], clause["clause"]))


class TheSubRange(Case):
    """A fit is confined to the declared tuning-only sub-range."""

    def test_the_sub_range_is_imported_not_restated(self):
        artifact = Committed.state()["artifact"]
        for key in ("trace_key", "axis_form", "first_unit", "last_unit",
                    "unit_count"):
            self.assertEqual(generate.TUNING_SUB_RANGE[key],
                             artifact["tuning_sub_range"][key], key)
        self.assertEqual(list(generate.TUNING_SUB_RANGE["units"]),
                         artifact["tuning_sub_range"]["units"])

    def test_a_unit_outside_the_sub_range_is_refused(self):
        sub_range = generate.TUNING_SUB_RANGE
        outside = sub_range["last_unit"] + 1
        refuses(self,
                lambda: classification.check_in_sub_range(
                    sub_range["trace_key"],
                    list(sub_range["units"]) + [outside]),
                "fitted_outside_the_declared_tuning_sub_range")

    def test_another_trace_is_refused(self):
        refuses(self,
                lambda: classification.check_in_sub_range(
                    "wikipedia-pageviews", [1, 2, 3]),
                "fitted_outside_the_declared_tuning_sub_range")

    def test_the_refusal_comes_before_any_value_is_read(self):
        """Order, not just outcome: a value already read cannot be unread.

        `sub_range_windows` is given a unit outside the range and a reader
        that would raise if the candidate list were touched at all.
        """
        state = Committed.state()
        sub_range = generate.TUNING_SUB_RANGE
        outside = sub_range["last_unit"] + 1

        class Tripwire(dict):
            def __getitem__(self, key):
                if key == "candidates":
                    raise AssertionError(
                        "the candidates were read before the sub-range check "
                        "refused")
                return dict.__getitem__(self, key)

        poisoned = {sub_range["trace_key"]:
                    Tripwire(state["extraction"][sub_range["trace_key"]])}
        refuses(self,
                lambda: classification.sub_range_windows(
                    poisoned, "60s", units=[outside]),
                "fitted_outside_the_declared_tuning_sub_range")

    def test_the_tripwire_also_covers_the_other_reader(self):
        """`fit_clause` calls `sub_range_widths` FIRST, not `sub_range_windows`.

        A guard on only one reader left the other walking the candidate list
        before anything refused. The tripwire is a plain object with no
        `candidates` at all, so `dict.get` cannot bypass it the way it
        bypasses an overridden `__getitem__` on a dict subclass.
        """
        sub_range = generate.TUNING_SUB_RANGE
        outside = sub_range["last_unit"] + 1

        class Tripwire:
            def get(self, key, default=None):
                raise AssertionError(
                    "the extraction was read before the sub-range check "
                    "refused (key %r)" % key)

            def __getitem__(self, key):
                raise AssertionError(
                    "the extraction was read before the sub-range check "
                    "refused (key %r)" % key)

        poisoned = {sub_range["trace_key"]: Tripwire()}
        for call in (
                lambda: classification.sub_range_widths(
                    poisoned, units=[outside]),
                lambda: classification.fit_clause(
                    next(c for c in classification.CLAUSES
                         if c["resolution"] == "fitted"),
                    poisoned, units=[outside])):
            refuses(self, call,
                    "fitted_outside_the_declared_tuning_sub_range")

    def test_an_unreadable_window_is_excluded_and_counted(self):
        """A missing statistic is reported, never substituted with a zero.

        Mutation evidence: replacing the `value is None` branch with `0.0`
        passed the whole suite. The window must leave `rows`, appear in
        `unreadable_units`, and the cut must equal `derived_cut` over exactly
        the survivors -- which a zero would not, since zero is the smallest
        value on either scale and would move the gap.
        """
        extraction = copy.deepcopy(Committed.state()["extraction"])
        sub_range = generate.TUNING_SUB_RANGE
        record = extraction[sub_range["trace_key"]]
        clause = next(c for c in classification.CLAUSES
                      if c["family"] == "burst" and c["clause"] == "magnitude")
        path = classification.measured_path(clause["reads"]).split(".")
        blanked = None
        for candidate in record["candidates"]:
            if candidate.get("measured") is None \
                    or candidate.get("width") != "60s" \
                    or candidate["axis_unit"]["index"] \
                    not in set(sub_range["units"]):
                continue
            node = candidate["measured"]
            for key in path[:-1]:
                node = node[key]
            node[path[-1]] = None
            blanked = candidate["axis_unit"]["index"]
            break
        self.assertIsNotNone(blanked, "no sub-range window to blank")

        fit = classification.fit_distribution(clause, extraction, "60s")
        self.assertEqual([blanked], fit["unreadable_units"])
        self.assertNotIn(blanked, [unit for _, unit in fit["rows"]])
        self.assertEqual(generate.TUNING_SUB_RANGE["unit_count"] - 1,
                         len(fit["rows"]))
        self.assertEqual(
            classification.derived_cut(fit["rows"], fit["scale_kind"]),
            classification.derived_cut(
                [(v, u) for v, u in fit["rows"]], fit["scale_kind"]))
        # And the published figure moves, which is what a substituted zero
        # would have hidden: the committed cut was drawn over fourteen.
        committed = next(
            row for row in Committed.state()["artifact"]["fitted_clauses"]
            if row["clause"] == "magnitude")
        at_60 = next(r for r in committed["at_width"] if r["width"] == "60s")
        self.assertEqual(generate.TUNING_SUB_RANGE["unit_count"],
                         at_60["window_count"])

    def test_blanking_every_window_but_one_refuses_the_width(self):
        """The second `clause_is_not_fitted_at_this_bucket_width` raise.

        One readable value is not a distribution, and the refusal names how
        many were unreadable rather than cutting over what is left.
        """
        extraction = copy.deepcopy(Committed.state()["extraction"])
        sub_range = generate.TUNING_SUB_RANGE
        record = extraction[sub_range["trace_key"]]
        clause = next(c for c in classification.CLAUSES
                      if c["family"] == "burst" and c["clause"] == "magnitude")
        path = classification.measured_path(clause["reads"]).split(".")
        kept = 0
        for candidate in record["candidates"]:
            if candidate.get("measured") is None \
                    or candidate.get("width") != "60s" \
                    or candidate["axis_unit"]["index"] \
                    not in set(sub_range["units"]):
                continue
            kept += 1
            if kept == 1:
                continue
            node = candidate["measured"]
            for key in path[:-1]:
                node = node[key]
            node[path[-1]] = None
        refusal = refuses(
            self,
            lambda: classification.fit_distribution(clause, extraction, "60s"),
            "clause_is_not_fitted_at_this_bucket_width")
        self.assertIn("carry no value", refusal.message)

    def test_the_sub_range_carries_two_widths_and_not_three(self):
        """Measured, not assumed: this is what makes the third width refuse."""
        extraction = Committed.state()["extraction"]
        widths = classification.sub_range_widths(extraction)
        self.assertEqual(["1s", "60s"], widths)
        for width in widths:
            self.assertEqual(
                generate.TUNING_SUB_RANGE["unit_count"],
                len(classification.sub_range_windows(extraction, width)),
                width)
        self.assertEqual(
            [], classification.sub_range_windows(extraction, "3600s"))

    def test_a_width_the_sub_range_cannot_carry_is_refused(self):
        extraction = Committed.state()["extraction"]
        clause = next(c for c in classification.CLAUSES
                      if c["family"] == "burst" and c["clause"] == "magnitude")
        refusal = refuses(
            self,
            lambda: classification.fit_distribution(clause, extraction,
                                                    "3600s"),
            "clause_is_not_fitted_at_this_bucket_width")
        for width in ("1s", "60s"):
            self.assertIn(width, refusal.message,
                          "the refusal does not name the widths the clause IS "
                          "fitted at")

    def test_a_clause_that_is_not_fitted_has_no_distribution(self):
        extraction = Committed.state()["extraction"]
        clause = next(c for c in classification.CLAUSES
                      if c["resolution"] == "awaits_record")
        refuses(self,
                lambda: classification.fit_distribution(clause, extraction,
                                                        "60s"),
                "the_clause_is_not_a_fitted_clause")

    def test_a_statistic_with_no_declared_scale_cannot_be_fitted(self):
        extraction = Committed.state()["extraction"]
        clause = dict(next(c for c in classification.CLAUSES
                           if c["clause"] == "magnitude"))
        clause["reads"] = "series.{width}.peak_to_mean"
        refuses(self,
                lambda: classification.fit_distribution(clause, extraction,
                                                        "60s"),
                "the_statistics_scale_is_not_declared")


class TheFittedClauses(Case):
    """The two neither-record clauses, recomputed from the records."""

    def fitted(self, family, clause):
        return next(row for row in Committed.state()["artifact"][
            "fitted_clauses"]
            if row["family"] == family and row["clause"] == clause)

    def test_exactly_two_clauses_are_fitted(self):
        fits = Committed.state()["artifact"]["fitted_clauses"]
        self.assertEqual([("burst", "magnitude"), ("periodic", "strength")],
                         sorted((row["family"], row["clause"])
                                for row in fits))

    def test_they_are_the_two_the_census_calls_reducible_to_neither_record(self):
        artifact = Committed.state()["artifact"]
        neither = sorted(
            (family["name"], clause)
            for family in artifact["families"]
            for clause in family["census_groups_answered_by"].get(
                "reducible_to_neither_record", []))
        self.assertEqual([("burst", "magnitude"), ("periodic", "strength")],
                         neither)

    def test_the_burst_distribution_matches_an_independent_reading(self):
        """Recomputed from the committed records, not compared to a literal."""
        reduce = classification.REDUCERS["value"]["function"]
        for row in self.fitted("burst", "magnitude")["at_width"]:
            expected = independent_sub_range_values(
                "series.{width}.peak_shape.peak_over_p99",
                lambda node: reduce(node), row["width"])
            self.assertEqual(
                sorted((value, unit) for value, unit in expected),
                sorted((w["value"], w["unit"]) for w in row["windows"]),
                row["width"])
            self.assertEqual(len(expected), row["window_count"])

    def test_the_burst_cut_is_recomputed_from_the_distribution(self):
        """Every published figure, recomputed by an independent walk."""
        for row in self.fitted("burst", "magnitude")["at_width"]:
            values = [w["value"] for w in row["windows"]]
            best, index, gaps, ordered = largest_gap(values, relative=True)
            cut = row["cut"]
            self.assertEqual(best, cut["largest_gap"], row["width"])
            self.assertEqual(index, cut["at_index"], row["width"])
            self.assertTrue(cut["fitted"], row["width"])
            self.assertEqual(ordered[index + 1], cut["boundary"], row["width"])
            self.assertEqual(
                sum(1 for value in values if value >= cut["boundary"]),
                cut["admits"], row["width"])
            self.assertEqual(max(g for i, g in enumerate(gaps) if i != index),
                             cut["next_largest_gap"], row["width"])

    def test_the_burst_cut_is_interior_at_both_widths(self):
        """Why `burst` computes a cut where `periodic` does not."""
        for row in self.fitted("burst", "magnitude")["at_width"]:
            index = row["cut"]["at_index"]
            self.assertNotIn(index, (0, row["window_count"] - 2),
                             "%s: the break is at an extreme index and the "
                             "cut still fitted" % row["width"])

    def test_the_burst_stability_result_is_recomputed(self):
        """The leave-one-out figures, recomputed by an INDEPENDENT walk.

        `independent_leave_one_out` re-implements the declared rule rather
        than calling `classification.leave_one_out`: comparing the tool to
        itself would have passed on any error inside it.
        """
        for row in self.fitted("burst", "magnitude")["at_width"]:
            # In axis-unit order, which is the order the sub-range is read
            # in: the partition is by outcome, but the lists inside it are in
            # deletion order and a different order is a different list.
            rows = [(w["value"], w["unit"])
                    for w in sorted(row["windows"], key=lambda r: r["unit"])]
            base, reproduce, moved, refused = independent_leave_one_out(
                rows, relative=True)
            published = row["leave_one_out"]
            self.assertEqual(base, row["cut"]["boundary"], row["width"])
            self.assertEqual(len(rows), published["deletions"], row["width"])
            self.assertEqual(reproduce, published["reproduce_the_boundary"],
                             row["width"])
            self.assertEqual(
                [{"dropped": unit, "boundary": boundary,
                  "relative_change": (boundary - base) / base}
                 for unit, boundary in moved],
                published["move_the_boundary"], row["width"])
            self.assertEqual(
                [{"dropped": unit, "guard": why}
                 for unit, why in refused],
                published["leave_the_fit_refused"], row["width"])
            self.assertEqual(generate.TUNING_SUB_RANGE["unit_count"],
                             published["deletions"])

    def test_the_burst_cut_rests_on_two_windows_at_every_width(self):
        """The measured reason it is not adopted, read from the artifact.

        Recomputed rather than quoted: the count of windows at or above the
        boundary and the count of deletions that leave the fit refused are
        both derived here from the published distribution.
        """
        for row in self.fitted("burst", "magnitude")["at_width"]:
            above = [w for w in row["windows"]
                     if w["value"] >= row["cut"]["boundary"]]
            self.assertEqual(
                len(above), row["leave_one_out"]["windows_on_the_admitting_side"],
                row["width"])
            refused = {r["dropped"]
                       for r in row["leave_one_out"]["leave_the_fit_refused"]}
            self.assertEqual(
                {w["unit"] for w in above}, refused,
                "%s: the deletions that refuse the fit are not exactly the "
                "windows above the boundary, so the published reason for "
                "withholding it does not follow from the data" % row["width"])

    def test_the_burst_clause_is_provisional_with_the_stability_as_the_reason(self):
        judgement = self.fitted("burst", "magnitude")["judgement"]
        self.assertFalse(judgement["adopted"])
        self.assertEqual("provisional", judgement["state"])
        self.assertIn("RESOLVES and is not adopted",
                      judgement["no_value_because"])
        self.assertEqual(["1s", "60s"],
                         judgement["computed_but_not_adopted_at_widths"])

    def test_the_periodic_distribution_matches_an_independent_reading(self):
        for row in self.fitted("periodic", "strength")["at_width"]:
            expected = independent_sub_range_values(
                "series.{width}.periodicity.lags", strongest_tested,
                row["width"])
            self.assertEqual(
                sorted((value, unit) for value, unit in expected),
                sorted((w["value"], w["unit"]) for w in row["windows"]),
                row["width"])

    def test_the_periodic_cut_is_declined_by_the_extreme_index_guard(self):
        """And the guard is proved to be WHAT declined it, not merely that it was.

        Recomputed: the largest absolute gap is found here by an independent
        walk and asserted to sit at index 0 -- between the single lowest value
        and the other thirteen -- which is the condition the guard names. The
        paired case `test_an_interior_break_one_step_in_does_fit` shows the
        same guard admits a break one position inward, so this is not a tool
        that declines everything.
        """
        for row in self.fitted("periodic", "strength")["at_width"]:
            values = [w["value"] for w in row["windows"]]
            best, index, _gaps, _ordered = largest_gap(values, relative=False)
            self.assertEqual(0, index,
                             "%s: the largest absolute gap is no longer at the "
                             "lowest index, so this case no longer tests the "
                             "guard it was written for" % row["width"])
            self.assertEqual(best, row["cut"]["largest_gap"], row["width"])
            self.assertFalse(row["cut"]["fitted"], row["width"])
            self.assertEqual("break_at_an_extreme_index",
                             row["cut"]["declined"]["guard"], row["width"])
            self.assertNotIn("boundary", row["cut"], row["width"])
            self.assertNotIn("leave_one_out", row, row["width"])

    def test_the_periodic_clause_names_the_guard_and_refuses_to_widen(self):
        judgement = self.fitted("periodic", "strength")["judgement"]
        self.assertFalse(judgement["adopted"])
        self.assertEqual(["break_at_an_extreme_index"],
                         judgement["declined_by_guards"])
        self.assertIn("break_at_an_extreme_index",
                      judgement["no_value_because"])
        self.assertIn("NOT widened", judgement["no_value_because"])

    def test_the_document_names_the_guard_for_the_periodic_clause(self):
        document = Committed.state()["document"]
        self.assertIn("### `periodic.strength`", document)
        self.assertIn("break_at_an_extreme_index", document)

    def test_the_adoption_branch_is_coherent_if_a_cut_is_ever_adopted(self):
        """The branch no committed clause reaches, exercised anyway.

        `clause_block` publishes `boundary_at_width` only for an adopted cut,
        and it reads that from the fit's own per-width rows. It read it off
        the judgement until this case was written, where no such key is set --
        so the first story to adopt a cut would have met a `KeyError` instead
        of a boundary. Reached by judging the committed `burst` fit as
        adopted, which is the only thing changed.
        """
        state = Committed.state()
        fit = next(row for row in state["artifact"]["fitted_clauses"]
                   if row["clause"] == "magnitude")
        adopted = copy.deepcopy(fit)
        adopted["judgement"] = dict(adopted["judgement"], adopted=True)
        clause = next(c for c in classification.CLAUSES
                      if c["family"] == "burst" and c["clause"] == "magnitude")
        block = classification.clause_block(
            clause, state["vocabulary"], state["records"],
            classification.declared_paths(state["vocabulary"]),
            {"burst.magnitude": adopted})
        self.assertTrue(block["resolves"])
        self.assertEqual(
            {row["width"]: row["cut"]["boundary"]
             for row in fit["at_width"] if row["cut"]["fitted"]},
            block["boundary_at_width"])

    def test_neither_fitted_clause_publishes_a_boundary_to_judge_against(self):
        """A declined or unadopted cut reaches no consumer.

        The figures stay under `fitted_clauses` for a reader to revisit; the
        clause itself carries no `boundary_at_width`, which is the only thing
        `classify` reads. A consumer cannot reach past the judgement.
        """
        for family in Committed.state()["artifact"]["families"]:
            for row in family["clauses"]:
                self.assertNotIn("boundary_at_width", row,
                                 "%s.%s" % (family["name"], row["clause"]))


class TheCensusTaxonomy(Case):
    """Read from the committed records, and checked in one direction."""

    def test_the_taxonomy_is_read_from_the_committed_records(self):
        extraction = Committed.state()["extraction"]
        taxonomy = classification.taxonomy_from_the_census(extraction)
        for record in extraction.values():
            self.assertEqual(record["family_boundary_taxonomy"]["groups"],
                             taxonomy["groups"])
        self.assertEqual(taxonomy["groups"],
                         Committed.state()["artifact"]["census_taxonomy"][
                             "groups"])

    def test_records_that_disagree_are_refused(self):
        extraction = copy.deepcopy(Committed.state()["extraction"])
        key = sorted(extraction)[0]
        extraction[key]["family_boundary_taxonomy"]["groups"][
            "reducible_to_neither_record"]["meaning"] = "something else"
        refuses(self,
                lambda: classification.taxonomy_from_the_census(extraction),
                "field_resolves_in_no_committed_record")

    def test_a_record_with_no_taxonomy_is_refused(self):
        extraction = copy.deepcopy(Committed.state()["extraction"])
        del extraction[sorted(extraction)[0]]["family_boundary_taxonomy"]
        refuses(self,
                lambda: classification.taxonomy_from_the_census(extraction),
                "field_resolves_in_no_committed_record")

    def test_every_group_the_census_names_is_answered_by_a_clause(self):
        for family in Committed.state()["artifact"]["families"]:
            for group in family["census_groups"]:
                answering = family["census_groups_answered_by"].get(group)
                self.assertTrue(
                    answering,
                    "the census puts %s in %s and no clause answers it"
                    % (family["name"], group))

    def test_dropping_the_clause_that_answers_a_group_fails_the_build(self):
        """Under-coverage is refused, and the message names the group."""
        clauses = [clause for clause in classification.CLAUSES
                   if not (clause["family"] == "burst"
                           and clause["resolution"] == "fitted")]
        clauses.append(dict(
            next(c for c in classification.CLAUSES
                 if c["family"] == "burst" and c["clause"] == "magnitude"),
            resolution="awaits_record", record=classification.DELAY_RECORD))
        state = Committed.state()
        with mock.patch.object(classification, "CLAUSES", clauses):
            refusal = refuses(
                self,
                lambda: classification.build(state["vocabulary"],
                                             state["records"],
                                             state["extraction"]),
                "the_clause_declaration_is_inconsistent")
        self.assertIn("reducible_to_neither_record", refusal.message)

    def test_an_unknown_group_fails_the_build(self):
        extraction = copy.deepcopy(Committed.state()["extraction"])
        for record in extraction.values():
            for row in record["family_boundary_taxonomy"]["families"]:
                if row["family"] == "ramp":
                    row["groups"] = ["a_group_this_tool_does_not_answer"]
        state = Committed.state()
        refusal = refuses(
            self,
            lambda: classification.build(state["vocabulary"],
                                         state["records"], extraction),
            "the_clause_declaration_is_inconsistent")
        self.assertIn("a_group_this_tool_does_not_answer", refusal.message)

    def test_the_reverse_direction_is_reported_rather_than_refused(self):
        """A clause beyond the census's groups is published, not rejected.

        `periodic`'s `degenerate_when` names a period shorter than
        provisioning can follow, which is a delay percentile the census's
        one-line `awaits` sentence for that family never had reason to
        mention. Reporting it is how a reader sees the declaration is wider
        than the census summary rather than in conflict with it.
        """
        artifact = Committed.state()["artifact"]
        beyond = {family["name"]: family["clauses_beyond_the_census_groups"]
                  for family in artifact["families"]
                  if family["clauses_beyond_the_census_groups"]}
        self.assertIn("periodic", beyond)
        self.assertIn("period_is_followable", beyond["periodic"])
        self.assertIn("checked_in_one_direction_only",
                      artifact["census_taxonomy"])
        self.assertIn("Beyond the groups the census names",
                      Committed.state()["document"])


class Classifying(Case):
    """`classify` over real committed windows, and the branches beyond them."""

    def test_the_signature_accepts_no_family_and_no_width(self):
        """SPEC.md's rule, enforced on the API rather than in prose.

        The family comes from measured content. `declaration` is the clause
        declaration to judge against -- not a claim about the window -- and no
        other parameter exists through which a caller could assert one.
        """
        import inspect
        parameters = list(
            inspect.signature(classification.classify).parameters)
        self.assertEqual(["measured", "declaration"], parameters)

    def test_the_width_comes_from_the_windows_own_measured_block(self):
        extraction = Committed.state()["extraction"]
        for trace_key, expected in (("worldcup98", {"1s", "60s"}),
                                    ("wikipedia-pageviews", {"3600s"})):
            widths = {classification.width_of(candidate["measured"])
                      for candidate in extraction[trace_key]["candidates"]
                      if candidate.get("measured") is not None}
            self.assertEqual(expected, widths, trace_key)

    def test_a_measured_block_with_no_bucket_seconds_is_refused(self):
        refuses(self, lambda: classification.width_of({"buckets": 10}),
                "field_resolves_in_no_committed_record")
        refuses(self, lambda: classification.width_of({"bucket_seconds": 0}),
                "field_resolves_in_no_committed_record")

    def test_every_committed_window_is_undecidable_with_its_clauses_named(self):
        """Graded on real committed measured blocks, not fixtures."""
        artifact = Committed.state()["artifact"]
        extraction = Committed.state()["extraction"]
        seen = 0
        for record in extraction.values():
            for candidate in record["candidates"]:
                if candidate.get("measured") is None:
                    continue
                seen += 1
                result = classification.classify(candidate["measured"],
                                                 declaration=artifact)
                self.assertEqual("undecidable", result["family"],
                                 candidate["candidate_id"])
                self.assertEqual([], result["matched"])
                self.assertEqual(
                    sorted(family["name"] for family in artifact["families"]),
                    sorted(result["unresolved_clauses"]),
                    "%s: not every family reported its open clauses"
                    % candidate["candidate_id"])
                for name, open_clauses in result["unresolved_clauses"].items():
                    self.assertTrue(open_clauses, name)
        self.assertEqual(
            sum(row["measured_windows"]
                for row in artifact["classification_coverage"]["by_trace"]),
            seen, "the coverage report counts a different number of measured "
                  "windows than this walk finds")

    def resolved_declaration(self, boundaries):
        """A declaration whose clauses resolve, to reach the matched branch.

        The committed declaration resolves nothing, so the satisfied and
        multi-match branches are unreachable through it. Passing a synthetic
        DECLARATION is not passing a family: the window is still judged on
        nothing but its own measured content.
        """
        families = []
        for name, (path, relation, boundary) in boundaries.items():
            families.append({
                "name": name,
                "clauses": [{
                    "clause": "only", "role": classification.FLOOR,
                    "resolution": "fitted", "reads": "series.{width}." + path,
                    "read_as": path, "reducer": "value",
                    "admits_when": relation, "resolves": True,
                    "boundary_at_width": {"60s": boundary},
                }],
                "unresolved_clauses": [],
            })
        return {"families": families}

    def test_a_window_that_satisfies_every_clause_is_classified(self):
        measured = {"bucket_seconds": 60, "peak_to_mean": 9.0}
        declaration = self.resolved_declaration(
            {"burst": ("peak_to_mean", ">=", 5.0)})
        result = classification.classify(measured, declaration=declaration)
        self.assertEqual("burst", result["family"])
        self.assertEqual(["burst"], result["matched"])

    def test_the_relation_decides_which_side_admits(self):
        """`>=` and `<=` are not interchangeable: one window, two answers."""
        measured = {"bucket_seconds": 60, "peak_to_mean": 9.0}
        above = classification.classify(
            measured,
            declaration=self.resolved_declaration(
                {"burst": ("peak_to_mean", ">=", 5.0)}))
        below = classification.classify(
            measured,
            declaration=self.resolved_declaration(
                {"burst": ("peak_to_mean", "<=", 5.0)}))
        self.assertEqual("burst", above["family"])
        self.assertEqual("undecidable", below["family"])
        self.assertIn("burst", below["clauses_not_satisfied"])

    def test_the_boundary_is_read_at_the_windows_own_width(self):
        """A boundary fitted at one width never judges another width's window."""
        declaration = self.resolved_declaration(
            {"burst": ("peak_to_mean", ">=", 5.0)})
        result = classification.classify(
            {"bucket_seconds": 1, "peak_to_mean": 9.0},
            declaration=declaration)
        self.assertEqual("undecidable", result["family"])
        self.assertIn("no boundary at 1s",
                      " ".join(result["clauses_not_satisfied"]["burst"]))

    def test_a_window_matching_two_families_is_refused(self):
        measured = {"bucket_seconds": 60, "peak_to_mean": 9.0,
                    "peak_shape": {"peak_over_p99": 4.0}}
        declaration = self.resolved_declaration({
            "burst": ("peak_to_mean", ">=", 5.0),
            "periodic": ("peak_shape.peak_over_p99", ">=", 2.0),
        })
        refusal = refuses(
            self,
            lambda: classification.classify(measured,
                                            declaration=declaration),
            "a_window_matches_more_than_one_family")
        for name in ("burst", "periodic"):
            self.assertIn(name, refusal.message)

    def test_a_field_that_does_not_resolve_in_the_window_is_named(self):
        declaration = self.resolved_declaration(
            {"burst": ("peak_to_mean", ">=", 5.0)})
        result = classification.classify({"bucket_seconds": 60},
                                         declaration=declaration)
        self.assertEqual("undecidable", result["family"])
        self.assertIn("resolves in no measured value",
                      " ".join(result["clauses_not_satisfied"]["burst"]))

    def test_an_enforced_elsewhere_clause_needs_no_boundary(self):
        """It resolves, and `classify` does not look for a number for it."""
        declaration = {"families": [{
            "name": "idle-to-active",
            "clauses": [{"clause": "quiet_is_measured_not_unobserved",
                         "role": classification.EXCLUDES,
                         "resolution": "enforced_elsewhere",
                         "reads": "series.{width}.zero_bucket_fraction",
                         "read_as": "zero_bucket_fraction",
                         "reducer": "value",
                         "admits_when": "declared elsewhere",
                         "resolves": True}],
            "unresolved_clauses": []}]}
        result = classification.classify({"bucket_seconds": 60},
                                         declaration=declaration)
        self.assertEqual("idle-to-active", result["family"])

    def test_the_default_declaration_path_works(self):
        """`classify(measured)` with no declaration builds the registered one.

        Exercised because it is the signature a consumer reaches for, and an
        unexercised default is where a rebuild that raises goes unnoticed.
        """
        candidate = next(
            candidate
            for candidate in Committed.state()["extraction"][
                "azure-functions-2019"]["candidates"]
            if candidate.get("measured") is not None)
        result = classification.classify(candidate["measured"])
        self.assertEqual("undecidable", result["family"])
        self.assertEqual("60s", result["width"])
        self.assertEqual(10, len(result["unresolved_clauses"]))

    def test_the_coverage_report_is_read_out_of_the_artifact(self):
        coverage = Committed.state()["artifact"]["classification_coverage"]
        self.assertEqual([{"outcome": "undecidable",
                           "windows": sum(row["measured_windows"]
                                          for row in coverage["by_trace"])}],
                         coverage["by_outcome"])
        for row in coverage["by_trace"]:
            self.assertEqual(row["measured_windows"], row["undecidable"])
            self.assertEqual(0, row["named_a_family"])

    def test_the_census_records_are_not_rewritten(self):
        """Decision C: no candidate record is touched and no hash moves.

        Checked against the records themselves: every one still reports
        `family: undecidable` under the census's own two outcome keys, and
        every committed record's stated hash still recomputes.
        """
        union = set()
        for name in sorted(os.listdir(classification.EXTRACTION_DIR)):
            if not name.endswith(".json"):
                continue
            record = json.loads(read(os.path.join(
                classification.EXTRACTION_DIR, name)))
            outcomes = set()
            for candidate in record["candidates"]:
                block = candidate.get("classification")
                if block is None:
                    continue
                self.assertEqual("undecidable", block["family"], name)
                outcomes |= set(block["families_by_outcome"])
            self.assertTrue(outcomes, name)
            self.assertTrue(
                outcomes <= CENSUS_OUTCOME_KEYS,
                "%s reports an outcome key the census did not: %s"
                % (name, sorted(outcomes - CENSUS_OUTCOME_KEYS)))
            union |= outcomes
        self.assertEqual(
            CENSUS_OUTCOME_KEYS, union,
            "the committed census no longer reports every outcome this case "
            "was written against, so it would no longer notice a record "
            "re-emitted against a resolving declaration")

    def test_the_cli_classifies_a_committed_record(self):
        code, out, err = run_cli(
            ["--classify", os.path.join(classification.EXTRACTION_DIR,
                                        "azure-functions-2019.json")])
        self.assertEqual(0, code, err)
        report = json.loads(out)
        self.assertTrue(report)
        for row in report:
            self.assertEqual("undecidable", row["family"])
            self.assertTrue(row["unresolved_clauses"])

    def test_the_cli_refuses_a_record_with_no_measured_window(self):
        with tempfile.TemporaryDirectory() as root:
            path = os.path.join(root, "empty.json")
            with open(path, "w", encoding="utf-8") as handle:
                json.dump({"trace_key": "x", "candidates": []}, handle)
            code, _out, err = run_cli(["--classify", path])
        self.assertEqual(1, code)
        self.assertIn("never an empty success", err)


class UnsourcedNumbers(Case):
    """No bare number under a path the artifact does not exempt."""

    def test_the_committed_artifact_carries_none(self):
        self.assertEqual(
            [], classification.check_no_unsourced_numbers(
                Committed.state()["artifact"]))

    def test_a_number_typed_into_a_clause_is_refused(self):
        registered = copy.deepcopy(Committed.state()["artifact"])
        registered["families"][0]["clauses"][0]["threshold_value"] = 2.5
        errors = classification.check_no_unsourced_numbers(registered)
        self.assertEqual(1, len(errors))
        self.assertIn("threshold_value", errors[0])
        self.assertIn("2.5", errors[0])

    def test_a_number_nested_inside_an_exempt_container_is_refused(self):
        """The hole the split declaration shipped once: an exemption that
        covered a container stopped the walk, and a number written deeper
        inside it passed unchecked."""
        registered = copy.deepcopy(Committed.state()["artifact"])
        registered["tuning_sub_range"]["units"] = {"secret_threshold": 3.5}
        errors = classification.check_no_unsourced_numbers(registered)
        # TWO errors, and the second is the point of the pair: swapping the
        # exempt list for a container both exposes the number AND leaves the
        # exemption covering nothing, so the walk reports the hidden value and
        # the now-inert exemption that would have hidden the next one.
        self.assertEqual(2, len(errors), errors)
        joined = " ".join(errors)
        self.assertIn("tuning_sub_range.units.secret_threshold", joined)
        self.assertIn("covers nothing", joined)
        self.assertTrue(
            any("tuning_sub_range.units is exempted" in e for e in errors),
            errors)

    def test_an_exemption_that_covers_nothing_is_refused(self):
        """The other half of the same hole: an open door with no value behind
        it today is where the first number ships unchecked."""
        registered = copy.deepcopy(Committed.state()["artifact"])
        del registered["classification_coverage"]["by_outcome"]
        errors = classification.check_no_unsourced_numbers(registered)
        self.assertEqual(1, len(errors))
        self.assertIn("covers nothing", errors[0])

    def test_the_exemption_is_scoped_to_a_full_path_not_a_key_name(self):
        """`boundary` is exempt under the cut and nowhere else.

        The split declaration learned this one twice: an exemption keyed by a
        bare key name exempts every value that key ever names, anywhere.
        """
        registered = copy.deepcopy(Committed.state()["artifact"])
        registered["families"][0]["boundary"] = 7.0
        errors = classification.check_no_unsourced_numbers(registered)
        self.assertEqual(1, len(errors))
        self.assertIn("families[0].boundary", errors[0])

    def test_every_exemption_names_why_it_is_a_measurement(self):
        for path, why in classification.THRESHOLD_CHECK_EXEMPT_PATHS.items():
            self.assertTrue(why.strip(), path)
            self.assertTrue(
                # "resolve" counts: a bound checked against every committed
                # record by `check_declared_bounds_resolve` has exactly the
                # provenance this test is looking for, stated as a check
                # rather than as a read.
                any(word in why.lower() for word in
                    ("read", "counted", "computed", "derived", "resolve",
                     "version")),
                "%s's exemption does not say what makes it a measurement "
                "rather than a bound: %r" % (path, why))

    def test_the_cli_refuses_rather_than_writing_an_unsourced_number(self):
        """And writes nothing: the check runs before either file is opened."""
        real_build = classification.build

        def with_an_invented_boundary(*args, **kwargs):
            declaration = real_build(*args, **kwargs)
            declaration["families"][0]["clauses"][0]["invented_boundary"] = 3.0
            return declaration

        with mock.patch.object(classification, "build",
                               with_an_invented_boundary), \
                tempfile.TemporaryDirectory() as root:
            artifact = os.path.join(root, "a.json")
            code, _out, err = run_cli([
                "--artifact", artifact,
                "--document", os.path.join(root, "d.md")])
            written = os.path.exists(artifact)
        self.assertEqual(1, code)
        self.assertIn("a_boundary_carries_an_unsourced_number", err)
        self.assertIn("invented_boundary", err)
        RAISED.add("a_boundary_carries_an_unsourced_number")
        self.assertFalse(written,
                         "the artifact was written before the check ran")


class ImportedNotRestated(Case):
    """What this tool reads from its neighbours rather than declaring again."""

    def test_the_state_precedence_comes_from_the_criteria_declaration(self):
        self.assertEqual(
            list(criteria_module.STATE_PRECEDENCE),
            Committed.state()["artifact"]["states"]["precedence"])

    def test_the_delay_record_is_the_criteria_declarations_own_wording(self):
        self.assertEqual(criteria_module.DELAY_RECORD["record"],
                         classification.DELAY_RECORD)

    def test_the_ladder_record_is_named_the_way_the_criteria_name_it(self):
        """Held together by reading criteria.py, so a rename cannot drift.

        The criteria declaration carries the ladder's wording inline rather
        than as a constant, so this is the only way to hold the two to one
        string without editing that file.
        """
        source = read(os.path.join(HERE, "criteria.py"))
        self.assertIn('"%s"' % classification.LADDER_RECORD, source,
                      "criteria.py does not name the capacity ladder with the "
                      "string this tool awaits, so the two declarations name "
                      "two records")

    def test_every_awaiting_clause_goes_through_the_threshold_model(self):
        """Resolved-or-provisional with no defaulting path, imported.

        Each awaiting clause's block is rebuilt here by calling
        `criteria.threshold` directly and compared, so a tool that wrote the
        provisional shape by hand -- and could therefore write a value into it
        -- fails.
        """
        for family in Committed.state()["artifact"]["families"]:
            for row in family["clauses"]:
                if row["resolution"] != "awaits_record":
                    continue
                block = row["threshold"]
                self.assertEqual("provisional", block["state"])
                self.assertIn("no_value_because", block)
                self.assertNotIn("resolved_per_trace", block)
                self.assertEqual("%s.%s" % (family["name"], row["clause"]),
                                 block["name"])
                self.assertIn(block["awaits_record"],
                              (classification.DELAY_RECORD,
                               classification.LADDER_RECORD))
                rebuilt = criteria_module.threshold(
                    name=block["name"], evidence_class=block["evidence_class"],
                    record=block["awaits_record"],
                    field=block["awaits_field"],
                    statistic=block["awaits_statistic"], why=block["why"])
                self.assertEqual(rebuilt, block,
                                 "%s.%s's threshold block is not what "
                                 "criteria.threshold builds"
                                 % (family["name"], row["clause"]))

    def test_every_awaiting_clause_is_application_evidence(self):
        """Generator and application evidence never interchange."""
        for family in Committed.state()["artifact"]["families"]:
            for row in family["clauses"]:
                if row["resolution"] == "awaits_record":
                    self.assertEqual("application",
                                     row["threshold"]["evidence_class"],
                                     "%s.%s" % (family["name"], row["clause"]))

    def test_an_undeclared_resolution_fails_the_build(self):
        clauses = copy.deepcopy(classification.CLAUSES)
        clauses[0]["resolution"] = "assumed"
        state = Committed.state()
        with mock.patch.object(classification, "CLAUSES", clauses):
            refuses(self,
                    lambda: classification.build(state["vocabulary"],
                                                 state["records"],
                                                 state["extraction"]),
                    "the_clause_declaration_is_inconsistent")

    def test_every_declared_resolution_kind_is_used(self):
        used = {clause["resolution"] for clause in classification.CLAUSES}
        self.assertEqual(set(classification.RESOLUTIONS), used,
                         "a resolution kind is declared and used by no clause, "
                         "or used and not declared")


class Ownership(Case):
    """Every gap is placed with a story, and the placement is graded."""

    def owners(self):
        return Committed.state()["artifact"]["who_owes_what_is_missing"]

    def test_every_awaited_record_is_placed(self):
        awaited = {c["record"] for c in classification.CLAUSES
                   if c["resolution"] == "awaits_record"}
        self.assertTrue(awaited, "no clause awaits a record at all")
        placed = {row["record"] for row in self.owners()["awaited_records"]}
        self.assertEqual(awaited, placed)

    def test_every_unexpressible_clause_is_owned(self):
        declared = {"%s.%s" % (c["family"], c["clause"])
                    for c in classification.CLAUSES
                    if c["resolution"] == classification.UNEXPRESSIBLE}
        self.assertTrue(declared)
        owned = set()
        for row in self.owners()["unexpressible_statistics"]:
            owned.update(row["clauses"])
        self.assertEqual(declared, owned)

    def test_a_clause_awaiting_an_unplaced_record_fails_the_build(self):
        clauses = [dict(c) for c in classification.CLAUSES]
        for clause in clauses:
            if clause["resolution"] == "awaits_record":
                clause["record"] = "a record no registry places"
                break
        state = Committed.state()
        with mock.patch.object(classification, "CLAUSES", clauses):
            refusal = refuses(
                self,
                lambda: classification.build(state["vocabulary"],
                                             state["records"],
                                             state["extraction"]),
                "the_clause_declaration_is_inconsistent")
        self.assertIn("no entry in AWAITED_RECORD_OWNERS", refusal.message)

    def test_an_owner_for_a_gap_that_closed_fails_the_build(self):
        """The reverse direction, which is how a ledger comes to describe
        work nobody owes: the clause stops being unexpressible and the owner
        entry still claims it."""
        clauses = [c for c in classification.CLAUSES
                   if c["resolution"] != classification.UNEXPRESSIBLE]
        state = Committed.state()
        with mock.patch.object(classification, "CLAUSES", clauses):
            refusal = refuses(
                self,
                lambda: classification.build(state["vocabulary"],
                                             state["records"],
                                             state["extraction"]),
                "the_clause_declaration_is_inconsistent")
        self.assertIn("which no clause declares unexpressible",
                      refusal.message)

    def test_each_owner_story_exists_in_the_calibration_spec(self):
        """Graded against the real story list, not against a plausible string.

        An owner naming a story that does not exist is worse than no owner:
        it reads as assigned and nobody is holding it.
        """
        if not os.path.exists(CALIBRATION_STORIES):
            self.skipTest("spec-calibration-records/stories.yaml is absent")
        text = read(CALIBRATION_STORIES)
        ids = set(re.findall(r'^- id: "(\d+)"', text, re.M))
        self.assertTrue(ids, "no story ids parsed out of the calibration spec")
        for row in self.owners()["awaited_records"]:
            match = re.search(r"Story 10\.(\d+) of spec-calibration-records",
                              row["owner_story"])
            self.assertTrue(match,
                            "%s's owner is not a spec-calibration-records "
                            "story: %r" % (row["record"], row["owner_story"]))
            self.assertIn(match.group(1), ids,
                          "%s is owned by Story 10.%s, which that spec does "
                          "not declare" % (row["record"], match.group(1)))

    def test_the_ad_29_step_is_the_specs_and_not_the_imported_strings(self):
        """The imported record string misattributes the delay record.

        `criteria.DELAY_RECORD` names "AD-29 step 7, the timebase"; SPEC.md
        fixes the per-condition delay distribution at step 6 and the timebase
        at step 7. The string is imported rather than forked, so this artifact
        carries the correct step beside it and publishes the defect.
        """
        delay = next(row for row in self.owners()["awaited_records"]
                     if row["record"] == classification.DELAY_RECORD)
        self.assertEqual("step 6", delay["ad_29_step"])
        self.assertIn("step 7", delay["record"],
                      "the imported string no longer carries the wrong step, "
                      "so this artifact's correction is stale -- drop the "
                      "defect note with it")
        self.assertIn(
            "step 6",
            delay["inherited_attribution_is_wrong_and_is_not_corrected_here"])
        self.assertIn("Story 10.9", delay["owner_story"])

    def test_neither_record_is_owed_by_this_epic(self):
        for row in self.owners()["awaited_records"]:
            self.assertIn("consume", row["owner_is_not_this_epic"].lower(),
                          row["record"])

    def test_the_document_names_every_owner(self):
        document = Committed.state()["document"]
        self.assertIn("## Who owes what is missing", document)
        for row in self.owners()["awaited_records"]:
            self.assertIn(row["owner_story"], document, row["record"])
        for row in self.owners()["unexpressible_statistics"]:
            self.assertIn(row["statistic_needed"], document)
            self.assertIn(row["blocks"], document)

    def test_the_signed_statistic_entry_names_the_unsigned_source(self):
        """The reason the sign is unrecoverable, read out of the real tool."""
        row = next(r for r in self.owners()["unexpressible_statistics"]
                   if "SIGNED" in r["statistic_needed"])
        self.assertIn("relative change", row["what_would_have_to_exist"])
        # Read out of the measuring tool itself: the statistic's own
        # docstring is where the sign is discarded, and if that line ever
        # stops saying so this gap may have closed and the owner entry is
        # stale.
        source = read(os.path.join(HERE, "characterize.py"))
        self.assertIn('"""|relative change| between consecutive buckets', source,
                      "characterize.py no longer describes its change "
                      "statistic as unsigned, so this gap may have closed")

    def test_the_signed_statistic_entry_names_what_it_blocks(self):
        row = next(r for r in self.owners()["unexpressible_statistics"]
                   if "SIGNED" in r["statistic_needed"])
        for downstream in ("9.14", "9.11"):
            self.assertIn(downstream, row["blocks"], downstream)


class Inputs(Case):
    """The tool reads committed artifacts and never the archive."""

    def test_it_names_no_dataset_path(self):
        source = read(os.path.join(HERE, "classification.py"))
        self.assertNotIn("Datasets", source,
                         "this tool must stay runnable on a checkout with no "
                         "archive; check-profiles runs it")

    def test_a_missing_extraction_directory_is_refused(self):
        with tempfile.TemporaryDirectory() as root:
            refuses(self,
                    lambda: classification.load_extraction_records(
                        os.path.join(root, "nope")),
                    "field_resolves_in_no_committed_record")

    def test_an_empty_extraction_directory_is_refused(self):
        with tempfile.TemporaryDirectory() as root:
            refuses(self,
                    lambda: classification.load_extraction_records(root),
                    "field_resolves_in_no_committed_record")

    def test_a_missing_vocabulary_is_refused(self):
        with tempfile.TemporaryDirectory() as root:
            refuses(self,
                    lambda: classification.load_vocabulary(
                        os.path.join(root, "vocabulary.json")),
                    "field_resolves_in_no_committed_record")

    def test_the_sub_range_trace_must_have_a_committed_record(self):
        extraction = {"wikipedia-pageviews":
                      Committed.state()["extraction"]["wikipedia-pageviews"]}
        refuses(self,
                lambda: classification.sub_range_windows(extraction, "60s"),
                "field_resolves_in_no_committed_record")

    def test_two_records_sharing_a_trace_key_are_refused(self):
        """Collapsing them would silently drop one trace's windows.

        A dict keyed by `trace_key` overwrote the first record with the
        second, and every count this artifact publishes is derived from that
        dict, so the loss would have been invisible.
        """
        state = Committed.state()
        key = sorted(state["extraction"])[0]
        with tempfile.TemporaryDirectory() as root:
            for name in ("a.json", "b.json"):
                with open(os.path.join(root, name), "w",
                          encoding="utf-8") as handle:
                    json.dump(state["extraction"][key], handle)
            refusal = refuses(
                self,
                lambda: classification.load_extraction_records(root),
                "field_resolves_in_no_committed_record")
        self.assertIn(key, refusal.message)

    def test_a_malformed_width_in_a_record_is_refused(self):
        """Widths are parsed, not guessed: `int(name[:-1])` raised instead."""
        extraction = copy.deepcopy(Committed.state()["extraction"])
        record = extraction[generate.TUNING_SUB_RANGE["trace_key"]]
        for candidate in record["candidates"]:
            if candidate.get("measured") is not None:
                candidate["width"] = "one minute"
                break
        refusal = refuses(self,
                          lambda: classification.sub_range_widths(extraction),
                          "field_resolves_in_no_committed_record")
        self.assertIn("one minute", refusal.message)

    def test_check_and_classify_are_two_commands(self):
        """`--classify` returns first, so accepting both checked nothing."""
        code, _out, err = run_cli(["--check", "--classify",
                                   os.path.join(HERE, "extraction",
                                                "worldcup98.json")])
        self.assertEqual(2, code)
        self.assertIn("two commands", err)

    def test_check_passes_against_the_committed_files(self):
        code, out, err = run_cli(["--check"])
        self.assertEqual(0, code, err)
        self.assertIn(
            Committed.state()["artifact"]["registration"]["content_sha256"],
            out)

    def test_check_fails_on_a_stale_document(self):
        with tempfile.TemporaryDirectory() as root:
            document = os.path.join(root, "CLASSIFICATION.md")
            with open(document, "w", encoding="utf-8") as handle:
                handle.write("# edited by hand\n")
            code, _out, err = run_cli(["--check", "--document", document])
        self.assertEqual(1, code)
        self.assertIn("STALE", err)

    def test_check_reports_a_missing_artifact(self):
        with tempfile.TemporaryDirectory() as root:
            code, _out, err = run_cli(
                ["--check", "--artifact", os.path.join(root, "gone.json")])
        self.assertEqual(1, code)
        self.assertIn("MISSING", err)


class TheDocument(Case):
    """What a reader can take out of CLASSIFICATION.md."""

    def test_every_family_has_a_section(self):
        document = Committed.state()["document"]
        for family in Committed.state()["artifact"]["families"]:
            self.assertIn("### `%s`" % family["name"], document)

    def test_every_clause_is_named_with_its_reason(self):
        document = Committed.state()["document"]
        for family in Committed.state()["artifact"]["families"]:
            for row in family["clauses"]:
                self.assertIn("**`%s`**" % row["clause"], document,
                              "%s.%s" % (family["name"], row["clause"]))
                self.assertIn(row["why"], document,
                              "%s.%s" % (family["name"], row["clause"]))

    def test_every_refusal_key_is_published_with_its_reason(self):
        document = Committed.state()["document"]
        for key, why in classification.REFUSAL_KEYS.items():
            self.assertIn("`%s`" % key, document, key)
            self.assertIn(why, document, key)

    def test_both_guards_are_published_with_what_they_refuse(self):
        document = Committed.state()["document"]
        for key, why in classification.FIT_GUARDS.items():
            self.assertIn("`%s`" % key, document, key)
            self.assertIn(why, document, key)

    def test_the_adoption_rule_is_published_as_a_decision(self):
        """`adopted: false` everywhere is a declared policy, not a hardcode.

        An automatic adoption rule would be a chosen threshold on the
        stability figures, so the tool adopts nothing and says why. Without
        the published rule, a reader meeting a value that never changes
        cannot tell a policy from an oversight.
        """
        document = Committed.state()["document"]
        rule = Committed.state()["artifact"]["cut_rule"]["adoption_rule"]
        self.assertIn("deliberately not automated", rule)
        self.assertIn("decision D", rule)
        self.assertIn(classification.sentence(rule), document,
                      "the adoption rule is declared and the generated "
                      "document does not carry it")

    def test_the_guards_provenance_is_published(self):
        """It is researcher degrees of freedom and the document says so."""
        document = Committed.state()["document"]
        self.assertIn("NOT specified in advance", document)
        self.assertIn("researcher degrees of freedom", document)
        self.assertIn("TUNING-ONLY", document)

    def test_each_published_figure_ties_back_to_its_source_record(self):
        """Every boundary in the document is a value in a committed record.

        Not 'the document equals the render', which cannot see an error inside
        the render: each boundary the document prints is looked up in the
        committed candidate records and must be some window's measured value.
        """
        document = Committed.state()["document"]
        artifact = Committed.state()["artifact"]
        printed = set(re.findall(r"`(\d+\.\d+)`", document))
        self.assertTrue(printed, "the document prints no figure at all")
        # Each fit's OWN `read_as` path, not `peak_over_p99` for all of them:
        # collecting one hardcoded statistic made the lookup set wider than
        # the clause it graded, so a boundary drawn over a different field
        # could have matched a value of this one by coincidence.
        for fit in artifact["fitted_clauses"]:
            reducer = classification.REDUCERS[fit["reducer"]]["function"]
            measured = set()
            for record in Committed.state()["extraction"].values():
                for candidate in record["candidates"]:
                    if candidate.get("measured") is None:
                        continue
                    value = reducer(criteria_module.dig(candidate["measured"],
                                                        fit["read_as"]))
                    if value is not None:
                        measured.add(repr(value))
            self.assertTrue(
                measured,
                "%s.%s's own path %r resolves in no committed window, so this "
                "test would pass vacuously"
                % (fit["family"], fit["clause"], fit["read_as"]))
            for row in fit["at_width"]:
                boundary = row["cut"].get("boundary")
                if boundary is None:
                    continue
                self.assertIn(repr(boundary), printed,
                              "the document does not print the boundary the "
                              "artifact carries for %s.%s at %s"
                              % (fit["family"], fit["clause"], row["width"]))
                self.assertIn(repr(boundary), measured,
                              "the boundary %r is not any window's measured "
                              "value of %s" % (boundary, fit["read_as"]))

    def test_the_coverage_table_is_in_the_document(self):
        document = Committed.state()["document"]
        for row in Committed.state()["artifact"][
                "classification_coverage"]["by_trace"]:
            self.assertIn(row["trace_key"], document)
            self.assertIn("`%d`" % row["measured_windows"], document)


class Wiring(Case):
    """That the gate runs this suite, and names what it runs."""

    def recipe(self):
        makefile = read(MAKEFILE)
        start = makefile.index("check-profiles: ")
        rest = makefile[start:]
        end = rest.index("\n\n") if "\n\n" in rest else len(rest)
        return rest[:end]

    def test_the_gate_runs_this_suite(self):
        self.assertIn("python3 test_classification.py", self.recipe(),
                      "check-profiles does not run this suite")

    def test_the_gates_description_names_the_current_number_of_suites(self):
        """Derived from the recipe's own list, never from a bare word.

        Three suites grade this count and `test_compile.py` hardcoded `9` and
        `"nine suites"` until this story moved it to the derivation the other
        two use. A number in prose is what goes stale; reading the list is
        what can catch it.
        """
        makefile = read(MAKEFILE)
        suites = re.findall(r"python3 (test_\w+\.py)", self.recipe())
        self.assertEqual(sorted(set(suites)), sorted(suites),
                         "a suite is listed twice in the recipe")
        for suite in suites:
            self.assertTrue(os.path.exists(os.path.join(HERE, suite)), suite)
        words = {8: "eight", 9: "nine", 10: "ten", 11: "eleven", 12: "twelve"}
        self.assertIn(len(suites), words,
                      "the suite count reached %d and this table stops short "
                      "of it. Add the word rather than deleting the assertion"
                      % len(suites))
        expected = "%s suites" % words[len(suites)]
        number_words = set(words.values()) | {
            "two", "three", "four", "five", "six", "seven", "thirteen",
            "fourteen", "fifteen"}
        stated = [w for w in re.findall(r"(\w+) suites", makefile)
                  if w.lower() in number_words]
        self.assertTrue(stated, "the Makefile states no suite count at all")
        wrong = [w for w in stated if "%s suites" % w != expected]
        self.assertEqual([], wrong,
                         "check-profiles runs %d suites (%s) and the Makefile "
                         "also says %s somewhere in it"
                         % (len(suites), expected,
                            ", ".join("%r suites" % w for w in wrong)))

    def test_the_skip_guard_stays_joined_to_the_run(self):
        guard = [line for line in self.recipe().splitlines()
                 if "python3 not found" in line]
        self.assertEqual(1, len(guard))
        self.assertTrue(guard[0].rstrip().endswith("; \\"),
                        "the skip guard must stay joined to its run with "
                        "`; \\` or the suites run anyway and fail with 127")

    def test_the_skip_notice_names_the_classification(self):
        guard = [line for line in self.recipe().splitlines()
                 if "python3 not found" in line][0]
        self.assertIn("classification", guard,
                      "the skip notice does not say the classification "
                      "boundaries went unverified in a run without python3")

    def test_every_suite_in_the_directory_is_in_the_recipe(self):
        """The direction the suite-count derivation cannot see.

        Deriving the count from the recipe's own list makes the count honest
        about what the recipe runs, and says nothing about a suite the recipe
        FORGOT -- which would simply lower the derived count and agree with
        itself.
        """
        suites = set(re.findall(r"python3 (test_\w+\.py)", self.recipe()))
        on_disk = {name for name in os.listdir(HERE)
                   if re.fullmatch(r"test_\w+\.py", name)}
        self.assertEqual(
            set(), on_disk - suites,
            "a suite exists in profiles/ and check-profiles does not run it")

    def test_the_readme_documents_the_declaration(self):
        readme = read(README)
        for name in ("classification.py", "classification.json",
                     "CLASSIFICATION.md", "test_classification.py"):
            self.assertIn(name, readme, name)
        for claim in ("clause set", "provisional", "generated"):
            self.assertIn(claim, readme, claim)

    def test_the_readme_states_the_same_suite_count_as_the_recipe(self):
        """The README says "all ten suites"; the recipe decides what ten is."""
        suites = re.findall(r"python3 (test_\w+\.py)", self.recipe())
        words = {8: "eight", 9: "nine", 10: "ten", 11: "eleven", 12: "twelve"}
        self.assertIn(len(suites), words, len(suites))
        readme = read(README)
        stated = [w for w in re.findall(r"(\w+) suites", readme)
                  if w.lower() in set(words.values())]
        self.assertTrue(stated, "the README states no suite count at all")
        self.assertEqual(
            [], [w for w in stated if w != words[len(suites)]],
            "check-profiles runs %d suites and the README says %s"
            % (len(suites), ", ".join("%r suites" % w for w in stated)))

    def test_the_readme_states_the_measured_window_total(self):
        """The census figure the README quotes is the one this tool counted."""
        coverage = Committed.state()["artifact"]["classification_coverage"]
        total = sum(row["measured_windows"] for row in coverage["by_trace"])
        readme = read(README)
        self.assertIn("{:,}".format(total), readme,
                      "the README does not carry the measured-window total "
                      "this artifact publishes (%d)" % total)
        self.assertEqual(
            total,
            sum(row["windows"] for row in coverage["by_outcome"]),
            "the two coverage tables disagree on how many windows there are")


if __name__ == "__main__":
    unittest.main(verbosity=2)
