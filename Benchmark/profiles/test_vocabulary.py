#!/usr/bin/env python3
"""Grade the family vocabulary and the split axis.

Two kinds of case, the same split `test_characterize.py` holds:

  * the derivation's logic against synthetic records with hand-written
    answers, so an axis decision is checked without the committed artifact
    agreeing with itself;
  * the committed artifact against the committed records, so what is on disk
    is what the tool builds from them -- including the content hash, which is
    the whole point of registering it.

Plus teeth: a leaked threshold, a missing family, a name outside the ten, a
field that resolves nowhere, and a span too short for any axis must each be
refused, and a case proves each refusal fires.

Run from `Benchmark/profiles/`, stdlib only.
"""

import json
import os
import unittest

import vocabulary as V

HERE = os.path.dirname(os.path.abspath(__file__))
REPO_ROOT = os.path.dirname(os.path.dirname(HERE))


def read(path):
    with open(path, encoding="utf-8") as handle:
        return handle.read()


def series(width_seconds=60, buckets=20160, epoch=None, extras=None):
    """A minimal series block carrying what the axis derivation reads."""
    block = {
        "bucket_seconds": width_seconds,
        "buckets": buckets,
        "span_seconds": buckets * width_seconds,
    }
    if epoch is not None:
        block["first_bucket_epoch_utc"] = epoch
    block.update(extras or {})
    return block


def record(key, decoded=True, series_blocks=None, day_structure=None,
           entities=None, not_decoded_reason=None):
    """A synthetic record.

    The undecoded reason goes under `not_decoded`, which is the key the
    committed records actually use. An earlier version of this helper invented
    `undecoded`, so every case built a record the tool could not read and the
    suite confirmed the bug instead of catching it. Field names in fixtures
    are checked against a real record now, not against memory.
    """
    out = {"trace_key": key, "decoded": decoded}
    if series_blocks:
        out["series"] = series_blocks
    if day_structure:
        out["day_structure"] = day_structure
    if entities is not None:
        out["per_entity"] = {"entities_total": entities}
    if not_decoded_reason:
        out["not_decoded"] = {"reason": not_decoded_reason}
    return out


class TheTenFamilies(unittest.TestCase):
    """The vocabulary is fixed, and departures from it are refused."""

    def test_exactly_the_ten_the_spec_fixes_are_declared(self):
        declared = [f["name"] for f in V.FAMILIES]
        self.assertEqual(sorted(V.CAP4_FAMILIES), sorted(declared))
        self.assertEqual(10, len(declared))
        V.check_family_names()

    def test_idle_to_active_is_present_and_is_the_one_that_was_added(self):
        """It is the coverage gap the predecessor corpus never closed.

        Asserted by name because it is the family most likely to be dropped
        as redundant with `static`: both hold still, and only this one makes
        the quiet stretch the question rather than filler.
        """
        self.assertIn("idle-to-active", V.CAP4_FAMILIES)
        family = next(f for f in V.FAMILIES if f["name"] == "idle-to-active")
        self.assertIn("quiet stretch", family["scored_on"]
                      + family["two_sided_because"])
        self.assertNotEqual(
            family["field"],
            next(f for f in V.FAMILIES if f["name"] == "static")["field"],
            "idle-to-active and static must not be read from one field, or "
            "the two are the same family under two names")

    def test_a_name_outside_the_ten_is_refused(self):
        original = list(V.FAMILIES)
        try:
            V.FAMILIES.append({"name": "spiky", "extends_shape": "step",
                               "scored_on": "x", "field": None, "gap": {},
                               "degenerate_when": "x",
                               "two_sided_because": "x"})
            with self.assertRaises(V.Refusal) as caught:
                V.check_family_names()
            self.assertIn("spiky", str(caught.exception))
            self.assertIn("the ten are fixed", str(caught.exception).lower())
        finally:
            V.FAMILIES[:] = original

    def test_a_missing_family_is_refused(self):
        original = list(V.FAMILIES)
        try:
            dropped = V.FAMILIES.pop()
            with self.assertRaises(V.Refusal) as caught:
                V.check_family_names()
            self.assertIn(dropped["name"], str(caught.exception))
            self.assertIn("All ten are declared or none is",
                          str(caught.exception))
        finally:
            V.FAMILIES[:] = original

    def test_a_duplicate_family_is_refused(self):
        original = list(V.FAMILIES)
        try:
            V.FAMILIES.append(dict(V.FAMILIES[0]))
            with self.assertRaises(V.Refusal) as caught:
                V.check_family_names()
            self.assertIn("duplicate", str(caught.exception))
        finally:
            V.FAMILIES[:] = original

    def test_every_family_states_both_ends(self):
        """The two-sided rule, asserted rather than trusted to review."""
        for family in V.FAMILIES:
            for field in ("scored_on", "degenerate_when",
                          "two_sided_because"):
                self.assertTrue(family.get(field),
                                "%s has no %s" % (family["name"], field))
            self.assertGreater(len(family["degenerate_when"]), 40,
                               "%s's degenerate end is too thin to be a "
                               "bound a later story can write against"
                               % family["name"])

    def test_every_family_extends_a_declared_shape(self):
        for family in V.FAMILIES:
            self.assertIn(family["extends_shape"], V.AD27_SHAPES,
                          family["name"])

    def test_a_family_either_names_a_field_or_declares_a_gap(self):
        for family in V.FAMILIES:
            if family["field"] is None:
                gap = family["gap"]
                for part in ("why", "needs", "consequence"):
                    self.assertTrue(gap.get(part),
                                    "%s's gap has no %s" % (family["name"],
                                                            part))
            else:
                self.assertTrue(family["field"].startswith("series."),
                                family["name"])


class FieldResolution(unittest.TestCase):
    """A family may not name a measurement that is not there."""

    def setUp(self):
        self.records = {"t": record("t", series_blocks={
            "60s": series(extras={"relative_change": {"p90": 0.5}})})}

    def test_a_field_that_resolves_is_reported_with_its_width(self):
        found = V.resolve_field(self.records,
                                "series.{width}.relative_change.p90")
        self.assertEqual([{"trace_key": "t",
                           "resolved_as": "series.60s.relative_change.p90"}],
                         found)

    def test_a_field_that_resolves_nowhere_refuses_the_build(self):
        original = list(V.FAMILIES)
        try:
            V.FAMILIES[0] = dict(V.FAMILIES[0],
                                 field="series.{width}.not_a_field")
            with self.assertRaises(V.Refusal) as caught:
                V.build_families(self.records)
            message = str(caught.exception)
            self.assertIn("not_a_field", message)
            self.assertIn("cannot later name a source measurement", message)
        finally:
            V.FAMILIES[:] = original

    def test_a_width_placeholder_tries_every_width_the_record_holds(self):
        records = {"t": record("t", series_blocks={
            "1s": series(width_seconds=1, extras={"x": 1}),
            "60s": series(extras={"x": 2}),
        })}
        found = V.resolve_field(records, "series.{width}.x")
        self.assertEqual(["series.1s.x", "series.60s.x"],
                         sorted(f["resolved_as"] for f in found))

    def test_a_path_without_the_placeholder_is_read_literally(self):
        records = {"t": record("t", entities=5,
                              series_blocks={"60s": series()})}
        self.assertEqual(
            [{"trace_key": "t", "resolved_as": "per_entity.entities_total"}],
            V.resolve_field(records, "per_entity.entities_total"))
        self.assertEqual([], V.resolve_field(records, "per_entity.nope"))


class SplitAxisDerivation(unittest.TestCase):
    """The axis comes from the record, and the hard case is the short span."""

    def test_a_record_with_its_own_day_structure_uses_the_day(self):
        row = V.axis_for("t", record("t", series_blocks={
            "1s": series(width_seconds=1, buckets=86400 * 10, epoch=1000)},
            day_structure={"day_numbers": 10, "row_label": "Provider date"}))
        self.assertEqual("day", row["axis"])
        self.assertEqual("day_structure.day_numbers", row["chosen_by"])
        self.assertEqual(10, row["units_available"])
        self.assertEqual("claimed", row["temporal_disjointness"])

    def test_a_record_with_day_files_uses_the_file_and_reads_its_length(self):
        row = V.axis_for("t", record("t", series_blocks={
            "60s": series(buckets=1440 * 14)},
            day_structure={"day_numbers": 14, "row_label": "Day file",
                           "minutes_per_day_file": 1440}))
        self.assertEqual("day_file", row["axis"])
        self.assertEqual("day file", row["guard_band_unit"])
        self.assertEqual("claimed", row["temporal_disjointness"])
        self.assertEqual("day_structure.minutes_per_day_file",
                         row["chosen_by"])
        self.assertIn("read from the record, not assumed", row["why"])
        self.assertFalse(row["has_wall_clock"])

    def test_a_day_file_shorter_than_a_diurnal_period_is_refused(self):
        """"One file is one diurnal period" is the guard band's whole basis.

        For a provider shipping six-hour files the sentence would be false,
        and a guard band of one file would be a quarter of the band the rule
        requires. The claim is read from the record rather than asserted.
        """
        with self.assertRaises(V.Refusal) as caught:
            V.axis_for("t", record("t", series_blocks={
                "60s": series(buckets=360 * 14)},
                day_structure={"day_numbers": 14, "row_label": "Day file",
                               "minutes_per_day_file": 360}))
        self.assertIn("not one diurnal period", str(caught.exception))

    def test_the_unit_and_its_sentence_come_from_one_condition(self):
        """A day-file record with a wall clock keeps both, and vice versa.

        Driving the unit off a label and the sentence off the epoch let the
        two disagree: a provider-date record with no clock claimed files, and
        a day-file record that gained a clock lost the sentence while keeping
        the file axis. Live data coupled the two, so only the coupled case
        was ever exercised.
        """
        with_clock = V.axis_for("t", record("t", series_blocks={
            "60s": series(buckets=1440 * 14, epoch=99)},
            day_structure={"day_numbers": 14, "row_label": "Day file",
                           "minutes_per_day_file": 1440}))
        self.assertEqual("day_file", with_clock["axis"])
        self.assertEqual("day file", with_clock["guard_band_unit"])
        self.assertTrue(with_clock["has_wall_clock"])
        self.assertIn("one diurnal period", with_clock["why"])

        no_clock_no_files = V.axis_for("t", record("t", series_blocks={
            "1s": series(width_seconds=1, buckets=86400 * 10)},
            day_structure={"day_numbers": 10, "row_label": "Provider date"}))
        self.assertEqual("day", no_clock_no_files["axis"])
        self.assertEqual("day", no_clock_no_files["guard_band_unit"])
        self.assertNotIn("file", no_clock_no_files["why"])

    def test_a_record_with_a_wall_clock_and_no_day_table_derives_the_day(self):
        row = V.axis_for("t", record("t", series_blocks={
            "3600s": series(width_seconds=3600, buckets=24 * 92, epoch=5000)}))
        self.assertEqual("day", row["axis"])
        self.assertIn("first_bucket_epoch_utc", row["chosen_by"])
        self.assertEqual(92, row["units_available"])

    def test_a_span_shorter_than_two_guard_bands_cannot_be_temporal(self):
        """The refusal that decides Alibaba, asserted on the arithmetic.

        A 12-hour span cannot hold two windows separated by a band of one
        diurnal period. The entity axis is not preferred here -- it is what is
        left once the arithmetic rules the temporal axis out.
        """
        twelve_hours = record("t", series_blocks={
            "60s": series(buckets=720)}, entities=1303)
        row = V.axis_for("t", twelve_hours)
        self.assertEqual("entity", row["axis"])
        self.assertEqual(1303, row["entities"])
        self.assertEqual("not claimed", row["temporal_disjointness"])
        self.assertEqual(43200, row["span_seconds"])
        self.assertEqual(2 * 86400, row["two_guard_bands_seconds"])
        self.assertLess(row["span_seconds"], row["two_guard_bands_seconds"])
        self.assertIn("arithmetic rules one out", row["why"])
        self.assertIn("not claimed", row["why"])

    def test_a_short_span_with_no_entities_is_refused_not_guessed(self):
        with self.assertRaises(V.Refusal) as caught:
            V.axis_for("t", record("t", series_blocks={
                "60s": series(buckets=720)}))
        message = str(caught.exception)
        self.assertIn("supports no split axis at all", message)
        self.assertIn("not something this tool may invent", message)

    def test_a_long_span_is_temporal_even_with_entities_present(self):
        """Entities do not win over a usable temporal axis.

        Order matters: a trace with both should split on time, because the
        temporal axis is the one that carries the disjointness guarantee.
        """
        row = V.axis_for("t", record("t", entities=99, series_blocks={
            "60s": series(buckets=1440 * 30, epoch=7)}))
        self.assertEqual("day", row["axis"])
        self.assertEqual("claimed", row["temporal_disjointness"])

    def test_an_undecoded_trace_is_a_row_saying_none_with_its_reason(self):
        row = V.axis_for("t", record(
            "t", decoded=False,
            not_decoded_reason="not a request-rate series"))
        self.assertEqual("none", row["axis"])
        self.assertEqual("not applicable", row["temporal_disjointness"])
        # The reason is carried whole; only its first letter is raised,
        # because it is joined as its own sentence.
        self.assertIn("not a request-rate series", row["why"].lower())
        self.assertTrue(row["why"].endswith("Not a request-rate series."))
        self.assertEqual("not_decoded.reason", row["chosen_by"])
        self.assertIsNone(row["guard_band_unit"])

    def test_an_undecoded_trace_with_no_reason_is_refused_not_defaulted(self):
        """No fallback string, because a fallback shipped once already.

        The first version defaulted to "the record states the reason" when it
        could not find one, and because it was reading a key the records do
        not carry, that default is what both undecoded rows said in the
        published artifact. A refusal cannot be shipped by accident.
        """
        with self.assertRaises(V.Refusal) as caught:
            V.axis_for("t", record("t", decoded=False))
        message = str(caught.exception)
        self.assertIn("not_decoded.reason", message)
        self.assertIn("never a blank", message)

    def test_a_decoded_record_with_no_span_is_refused_not_granted_an_axis(self):
        """Without a span the guard-band arithmetic cannot run.

        The earlier guard read `span_seconds is not None and span < needed`,
        so a record with no span skipped the test entirely and was handed a
        temporal axis without the check that qualifies one.
        """
        with self.assertRaises(V.Refusal) as caught:
            V.axis_for("t", record("t", series_blocks={
                "60s": {"bucket_seconds": 60, "buckets": 100,
                        "first_bucket_epoch_utc": 5}}))
        self.assertIn("span_seconds", str(caught.exception))
        self.assertIn("cannot be qualified", str(caught.exception))

    def test_a_decoded_record_with_no_series_is_refused(self):
        with self.assertRaises(V.Refusal) as caught:
            V.axis_for("t", record("t"))
        self.assertIn("no series", str(caught.exception))
        self.assertIn("none may be guessed", str(caught.exception))

    def test_a_decoded_record_with_no_axis_at_all_is_refused(self):
        with self.assertRaises(V.Refusal) as caught:
            V.axis_for("t", record("t", series_blocks={
                "60s": series(buckets=1440 * 30)}))
        self.assertIn("no axis can be derived", str(caught.exception))

    def test_the_entity_axis_always_carries_the_limitation_in_words(self):
        """A later story must record it, so it cannot be left to inference."""
        for rec in (record("t", series_blocks={"60s": series(buckets=720)},
                           entities=10),
                    record("t", series_blocks={"60s": series(buckets=99999)},
                           entities=10)):
            row = V.axis_for("t", rec)
            self.assertEqual("entity", row["axis"])
            self.assertIn("temporal disjointness is **not claimed**",
                          row["why"])


class Registration(unittest.TestCase):
    """One artifact, one hash, recomputable from the artifact itself."""

    def setUp(self):
        self.declaration = {"a": 1, "b": {"c": [1, 2, 3]}}

    def test_the_hash_is_over_content_not_serialization(self):
        other = {"b": {"c": [1, 2, 3]}, "a": 1}
        self.assertEqual(V.content_hash(self.declaration),
                         V.content_hash(other))

    def test_any_content_change_changes_the_hash(self):
        changed = {"a": 1, "b": {"c": [1, 2, 4]}}
        self.assertNotEqual(V.content_hash(self.declaration),
                            V.content_hash(changed))

    def test_the_registration_block_is_excluded_from_its_own_hash(self):
        registered = V.register(self.declaration)
        stated, recomputed, ok = V.verify_registration(registered)
        self.assertTrue(ok)
        self.assertEqual(stated, recomputed)
        self.assertEqual(V.content_hash(self.declaration), stated)

    def test_an_edited_artifact_fails_with_both_hashes_reported(self):
        registered = V.register(self.declaration)
        registered["a"] = 2
        stated, recomputed, ok = V.verify_registration(registered)
        self.assertFalse(ok)
        self.assertNotEqual(stated, recomputed)
        self.assertTrue(stated and recomputed,
                        "both hashes must be reported; quoting one as "
                        "authoritative hides which side moved")

    def test_an_artifact_with_no_registration_block_is_refused(self):
        with self.assertRaises(V.Refusal) as caught:
            V.verify_registration(self.declaration)
        self.assertIn("no registration block", str(caught.exception))

    def test_one_hash_covers_both_declarations(self):
        """The halves are fixed together or not at all."""
        registered = V.register({"family_vocabulary": {"x": 1},
                                 "split_axis": {"y": 2}})
        self.assertIn("both declarations",
                      registered["registration"]["covers"])
        moved = dict(registered)
        moved["split_axis"] = {"y": 3}
        _stated, _recomputed, ok = V.verify_registration(moved)
        self.assertFalse(ok, "a change to the axis half must move the hash "
                             "that the vocabulary half is read under")


class NoThresholds(unittest.TestCase):
    """This story declares; it does not threshold."""

    def test_the_committed_artifact_carries_none(self):
        registered = json.loads(read(V.ARTIFACT))
        errors = V.check_no_thresholds(registered)
        self.assertEqual([], errors, "\n".join(errors))

    def test_a_leaked_threshold_is_caught_and_the_line_is_quoted(self):
        for leaked in ("at least 0.6 of its buckets",
                       "a fraction of at least 0.25",
                       "where occupancy > 80",
                       "more than 30% of the window"):
            errors = V.check_no_thresholds({"family_vocabulary": {
                "families": [{"scored_on": leaked}]}})
            self.assertEqual(1, len(errors),
                             "%r was not caught: %s" % (leaked, errors))
            # Corrected 2026-12-23: the refusal names `classification.py`
            # (Story 9.13), which actually owns the boundary. It named "the
            # window-admission story" until then, and that story's frozen
            # Never-list excluded classifying a window -- so the message sent
            # a reader to a story that did not own what it was refusing on
            # behalf of.
            self.assertIn("classification.py", errors[0])
            self.assertNotIn("window-admission story", errors[0])

    def test_describing_a_behaviour_without_a_number_is_allowed(self):
        clean = ("a long run at one level, with bucket-to-bucket movement "
                 "small enough that the level does not change")
        self.assertEqual([], V.check_no_thresholds({"x": clean}))

    def test_an_exempt_field_is_a_measured_count_not_a_threshold(self):
        """The exemptions are named, and only the named ones are skipped."""
        self.assertEqual([], V.check_no_thresholds(
            {"units_available": 92, "entities": 1303,
             "diurnal_period_seconds": 86400}))
        for key in V.THRESHOLD_CHECK_EXEMPT_KEYS:
            self.assertTrue(V.THRESHOLD_CHECK_EXEMPT_KEYS[key],
                            "%s is exempt with no reason given" % key)
        # The exemption is by key, not by pattern: the same digits in prose
        # under any other key still fail.
        self.assertEqual(
            1, len(V.check_no_thresholds({"scored_on": "at least 92 days"})))


class CommittedArtifacts(unittest.TestCase):
    """What is on disk is what the tool builds from the committed records."""

    @classmethod
    def setUpClass(cls):
        cls.records = V.load_records()
        cls.registered = json.loads(read(V.ARTIFACT))
        cls.document = read(V.DOCUMENT)

    def test_the_artifact_is_what_the_tool_builds_from_the_records(self):
        rebuilt = V.register(V.build(self.records))
        self.assertEqual(rebuilt, self.registered,
                         "vocabulary.json is stale against the committed "
                         "records; re-run vocabulary.py")

    def test_the_document_is_what_the_tool_renders_from_the_artifact(self):
        self.assertEqual(V.render(self.registered), self.document,
                         "VOCABULARY.md is stale or hand-edited; re-run "
                         "vocabulary.py")

    def test_the_committed_hash_recomputes(self):
        stated, recomputed, ok = V.verify_registration(self.registered)
        self.assertTrue(ok, "stated %s, recomputed %s" % (stated, recomputed))

    def test_every_held_trace_has_an_axis_row(self):
        rows = {r["trace_key"]: r
                for r in self.registered["split_axis"]["per_trace"]}
        self.assertEqual(sorted(self.records), sorted(rows))
        for key, row in rows.items():
            self.assertIn(row["axis"], ("day", "day_file", "entity", "none"))
            self.assertTrue(row["why"], key)
            self.assertIn(row["temporal_disjointness"],
                          ("claimed", "not claimed", "not applicable"))

    def test_alibaba_carries_the_entity_axis_and_the_stated_limitation(self):
        """The human's decision, held to the artifact rather than the spec."""
        row = next(r for r in self.registered["split_axis"]["per_trace"]
                   if r["trace_key"] == "alibaba-microservices-v2021")
        self.assertEqual("entity", row["axis"])
        self.assertEqual("not claimed", row["temporal_disjointness"])
        self.assertLess(row["span_seconds"], row["two_guard_bands_seconds"])
        self.assertIn("not claimed", row["why"])

    def test_the_undecoded_traces_are_rows_not_omissions(self):
        rows = {r["trace_key"]: r
                for r in self.registered["split_axis"]["per_trace"]}
        undecoded = [key for key, rec in self.records.items()
                     if not rec.get("decoded", True)]
        self.assertTrue(undecoded, "the fixture expects undecoded traces")
        for key in undecoded:
            self.assertEqual("none", rows[key]["axis"])

    def test_every_declared_field_resolves_or_is_a_declared_gap(self):
        for family in self.registered["family_vocabulary"]["families"]:
            if family["field"] is None:
                self.assertIn("declared_gap", family, family["name"])
            else:
                self.assertTrue(family["field_resolves_in"], family["name"])
                for entry in family["field_resolves_in"]:
                    self.assertIsNotNone(
                        V.dig(self.records[entry["trace_key"]],
                              entry["resolved_as"]),
                        "%s claims %s" % (family["name"],
                                          entry["resolved_as"]))

    def test_the_two_declared_gaps_are_the_expected_two(self):
        """Named, so a third appearing is a prompt rather than a silence."""
        gaps = sorted(f["name"] for f in
                      self.registered["family_vocabulary"]["families"]
                      if f["field"] is None)
        self.assertEqual(["mixed-real", "saturation"], gaps)

    def test_the_artifact_sets_no_role_and_classifies_no_trace(self):
        """Boundary: roles were settled by the characterization, not here.

        The line is between *field provenance* and *classification*. Saying
        "this field exists in these records" is provenance and is the point of
        naming a field at all -- a later criterion has to know where its
        source measurement is carried. Saying "worldcup98 is periodic" is a
        classification and belongs to the extraction story. So the two keys
        that exist to carry provenance may name traces, and no other part of a
        family's declaration may.
        """
        text = json.dumps(self.registered, ensure_ascii=False)
        self.assertNotIn("selected — real-trace window candidate", text)
        self.assertNotIn("context only", text)
        provenance = {"field_resolves_in", "supporting_fields"}
        for family in self.registered["family_vocabulary"]["families"]:
            judgemental = {k: v for k, v in family.items()
                           if k not in provenance}
            blob = json.dumps(judgemental, ensure_ascii=False)
            for key in self.records:
                self.assertNotIn(
                    '"%s"' % key, blob,
                    "family %s names trace %s outside its field provenance, "
                    "which is a classification"
                    % (family["name"], key))

    def test_field_provenance_names_traces_and_nothing_else_does(self):
        """The previous case is only meaningful if provenance really is there.

        Without this, narrowing the check to exclude two keys could pass
        because those keys are empty rather than because the separation holds.
        """
        named = set()
        for family in self.registered["family_vocabulary"]["families"]:
            for entry in family.get("field_resolves_in", []):
                named.add(entry["trace_key"])
        self.assertTrue(named, "no family carries field provenance at all, so "
                               "the separation test proves nothing")
        self.assertTrue(named <= set(self.records))

    def test_no_undecoded_row_shipped_a_fallback_instead_of_its_reason(self):
        """The bug this suite confirmed once, asserted against what shipped.

        Every fixture case can pass while the committed artifact is wrong if
        the fixtures use a key the records do not. So this reads the artifact
        and the records together: each `none` row must carry its own record's
        reason, verbatim.
        """
        rows = {r["trace_key"]: r
                for r in self.registered["split_axis"]["per_trace"]}
        checked = 0
        for key, rec in self.records.items():
            if rec.get("decoded", True):
                continue
            checked += 1
            reason = V.dig(rec, "not_decoded.reason")
            self.assertTrue(reason, "%s has no recorded reason" % key)
            self.assertIn(reason.rstrip(".").lower(),
                          rows[key]["why"].lower(),
                          "%s's axis row does not carry its record's own "
                          "reason" % key)
        self.assertEqual(2, checked,
                         "expected the two undecoded traces; if that changed, "
                         "this count is the prompt to check why")

    def test_the_rendered_figures_come_from_the_artifact(self):
        """Render-equality cannot catch an error inside render().

        It did not catch a column headed "Traces" that counted trace-and-width
        pairs. So every backticked integer in the document is held to a number
        the artifact actually carries, the same way the characterization
        report is held to its records.
        """
        import re as _re
        numbers = set()

        def walk(node):
            if isinstance(node, dict):
                for value in node.values():
                    walk(value)
            elif isinstance(node, list):
                for value in node:
                    walk(value)
            elif isinstance(node, bool):
                return
            elif isinstance(node, (int, float)):
                numbers.add(str(node))

        walk(self.registered)
        # The counts the table derives are legitimately not stored as fields.
        for family in self.registered["family_vocabulary"]["families"]:
            entries = family.get("field_resolves_in", [])
            numbers.add(str(len(entries)))
            numbers.add(str(len({e["trace_key"] for e in entries})))

        missing = []
        for line in self.document.splitlines():
            for token in _re.findall(r"`([^`]+)`", line):
                if _re.match(r"^\d+$", token) and token not in numbers:
                    missing.append("%r is in the document and in no field of "
                                   "the artifact: %s" % (token, line.strip()))
        self.assertEqual([], missing, "\n".join(missing))

    def test_the_traces_and_resolutions_columns_count_different_things(self):
        """The mislabel that render-equality could not see.

        A trace measured at two widths contributes one trace and two
        resolutions, so the two columns must differ somewhere or one of them
        is not measuring what its header says.
        """
        differ = False
        for family in self.registered["family_vocabulary"]["families"]:
            entries = family.get("field_resolves_in", [])
            if not entries:
                continue
            traces = len({e["trace_key"] for e in entries})
            if traces != len(entries):
                differ = True
                self.assertLess(traces, len(entries))
        self.assertTrue(differ,
                        "no family distinguishes traces from resolutions, so "
                        "this check proves nothing about the two columns")

    def test_the_document_states_the_hash_it_was_rendered_from(self):
        self.assertIn(self.registered["registration"]["content_sha256"],
                      self.document)

    def test_the_banner_warns_the_document_is_generated(self):
        self.assertTrue(self.document.startswith("<!--"))
        self.assertIn("Do not edit by hand", self.document)


class TheToolRunsAsACommand(unittest.TestCase):
    def test_check_mode_passes_against_the_committed_artifact(self):
        self.assertEqual(0, V.main(["--check"]))

    def test_check_mode_fails_against_a_missing_artifact(self):
        self.assertEqual(1, V.main(["--check", "--artifact",
                                    os.path.join(HERE, "no-such-file.json")]))

    def test_a_missing_records_directory_is_refused_with_the_path(self):
        self.assertEqual(1, V.main(["--records",
                                    os.path.join(HERE, "no-such-dir")]))


if __name__ == "__main__":
    unittest.main(verbosity=2)
