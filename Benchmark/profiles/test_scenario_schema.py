#!/usr/bin/env python3
"""The scenario-schema half of check-profiles.

stdlib unittest only, by project convention. What this suite grades:

  * the reconstruction chain's ARITHMETIC against hand-computed synthetic
    series -- re-aggregation, the floor anchoring rule, and the fact that
    floor and round-half-up produce different files;
  * every refusal in the story's I/O matrix, by key, against a committed
    golden vector whose expected outcome is hand-written;
  * that the vector set DISCRIMINATES a band lookup from a ceil(units)
    multiplication, rather than merely covering the matrix row -- the
    difference between a check and an existence test;
  * the omission attack as its own case: a file that simply does not name the
    capacity ladder is still refused, and the refusal names the field that
    forced the dependency;
  * that every field path this tool declares RESOLVES in the committed
    upstream artifact, not merely that an unknown path is refused. Two
    stories in this epic shipped a declared path that resolved in no record
    because each tool refused unknown paths while nothing asserted the
    declared ones were known;
  * independence from `cmd/profile-runner`: the schema's structural field
    names against the runner's own json tags, and that no tool under
    `profiles/` reads a path under `cmd/`.

One deliberate exception to that last rule: THIS FILE reads
`cmd/profile-runner/main.go` to parse the runner's json tags, because the
acceptance criterion is that the two name sets are compared. The assertion is
therefore scoped to the committed tools, not to the suite that grades them.
"""

import builtins
import contextlib
import copy
import io as _io
import json
import os
import re
import shutil
import subprocess
import tempfile
import unittest

import scenario_schema as ss

HERE = os.path.dirname(os.path.abspath(__file__))
BENCHMARK = os.path.dirname(HERE)
REPO_ROOT = os.path.dirname(BENCHMARK)
GOLDEN = os.path.join(HERE, "golden")
MANIFEST = os.path.join(GOLDEN, "expected.json")
RUNNER = os.path.join(BENCHMARK, "cmd", "profile-runner", "main.go")

# The tools of this component that are held to "reads nothing under cmd/".
#
# Every committed tool belongs here, and the omission has recurred: Story 9.6's
# `extract.py` and Story 9.7's `generate.py` both shipped unswept by this guard
# because nobody added them. Story 9.9 adds all three at once -- its own
# `compile.py` included, with NO exception granted. The compiler is the one
# place the scenario and profile representations meet, but it needs no path
# under the runner's directory to do that: the floor definitions live in
# `trace-replay/`, and only `test_compile.py` parses the runner's source for
# its json tags, which this guard never sweeps because test files are not
# committed tools. So the guard stays strictly stronger than before rather than
# gaining its first hole.
COMMITTED_TOOLS = ("scenario_schema.py", "characterize.py", "vocabulary.py",
                   "criteria.py", "extract.py", "generate.py", "compile.py")


def read(path):
    with open(path, encoding="utf-8") as handle:
        return handle.read()


def load(path):
    with open(path, encoding="utf-8") as handle:
        return json.load(handle)


class Fixtures:
    """Built once; every case reads the committed artifacts, not copies."""

    _state = None

    @classmethod
    def state(cls):
        if cls._state is None:
            records, vocabulary, registered = ss.build_registered()
            cls._state = {
                "records": records,
                "vocabulary": vocabulary,
                "registered": registered,
                "schema_hash":
                    registered["registration"]["content_sha256"],
                "manifest": load(MANIFEST),
            }
        return cls._state


def validate(doc, path):
    state = Fixtures.state()
    return ss.validate(doc, path, records=state["records"],
                       vocabulary=state["vocabulary"],
                       schema_content_sha256=state["schema_hash"])


def golden(name):
    return load(os.path.join(GOLDEN, name))


def restamp(doc):
    """Re-register a mutated copy, so a mutation is not masked by the hash."""
    doc["registration"]["content_sha256"] = ss.scenario_content_hash(doc)
    return doc


# ---------------------------------------------------------------------------
# The registered declaration
# ---------------------------------------------------------------------------

class TheRegisteredDeclaration(unittest.TestCase):

    def setUp(self):
        self.state = Fixtures.state()

    def test_the_committed_pair_is_what_the_tool_builds(self):
        text, document = ss.rendered(self.state["registered"])
        self.assertEqual(text, read(ss.ARTIFACT),
                         "scenario-schema.json is not what scenario_schema.py "
                         "builds. Regenerate it; never edit it")
        self.assertEqual(document, read(ss.DOCUMENT),
                         "SCHEMA.md is not what scenario_schema.py renders. "
                         "Regenerate it; never edit it")

    def test_the_content_hash_recomputes(self):
        committed = load(ss.ARTIFACT)
        self.assertEqual(committed["registration"]["content_sha256"],
                         ss.content_hash(committed))
        self.assertEqual(self.state["schema_hash"],
                         ss.verify_registration(committed))

    def test_an_edited_artifact_is_refused_reporting_both_hashes(self):
        edited = copy.deepcopy(load(ss.ARTIFACT))
        edited["scenario_schema_version"] = 99
        with self.assertRaises(ss.Refusal) as caught:
            ss.verify_registration(edited)
        self.assertEqual("content_hash_mismatch", caught.exception.key)
        self.assertIn(edited["registration"]["content_sha256"],
                      str(caught.exception))
        self.assertIn(ss.content_hash(edited), str(caught.exception))

    def test_the_document_states_the_hash_it_was_rendered_under(self):
        self.assertIn(self.state["schema_hash"], read(ss.DOCUMENT))

    def test_the_document_carries_every_refusal_key_the_tool_can_raise(self):
        """A refusal a reader cannot look up is a refusal nobody can act on."""
        document = read(ss.DOCUMENT)
        missing = [key for key in ss.REFUSAL_KEYS if key not in document]
        self.assertEqual([], missing,
                         "SCHEMA.md does not document %s" % missing)

    def test_the_document_states_the_interval_convention_and_the_floor_rule(self):
        document = read(ss.DOCUMENT)
        self.assertIn("[lower, upper)", document)
        self.assertIn("**floor**", document)
        self.assertIn("takes the HIGHER replica count", document)

    def test_the_fixtures_numbers_are_quoted_in_neither_document(self):
        """Decision C: a fixture's numbers are never quoted as capacity."""
        vector = golden("accept-worldcup98-day10360-lookup-gap.json")
        scale = vector["demand"]["scale"]
        # The edges that make the table a fixture are the ones that are NOT
        # whole capacity units; 0 and one whole-unit edge are not quotable
        # figures and the scale itself is representation, not capacity.
        edges = [e for e in vector["replica_bands"]["edges"]
                 if e and e % scale]
        self.assertTrue(edges, "the fixture table has no non-whole-unit edge, "
                               "so it discriminates nothing")
        for label, path in (("SCHEMA.md", ss.DOCUMENT),
                            ("scenario-schema.json", ss.ARTIFACT),
                            ("README.md", os.path.join(HERE, "README.md"))):
            text = read(path)
            for edge in edges:
                self.assertNotIn(
                    str(edge), text,
                    "%s quotes the fixture band edge %d. The fixture's "
                    "numbers are a test vector and are never quoted as "
                    "capacity anywhere" % (label, edge))

    def test_the_registry_of_record_kinds_is_closed_and_states_its_gaps(self):
        for kind, block in ss.RECORD_KINDS.items():
            self.assertIn("what_it_is", block, kind)
            if block["exists"]:
                self.assertIn("resolves_as", block, kind)
            else:
                self.assertTrue(block.get("why_not"),
                                "%s is declared missing with no reason" % kind)
        self.assertFalse(ss.RECORD_KINDS["capacity_ladder"]["exists"])
        self.assertFalse(ss.RECORD_KINDS["delay_distribution"]["exists"])
        self.assertTrue(ss.RECORD_KINDS["characterization"]["exists"])

    def test_the_self_checks_on_the_declaration_pass_and_have_teeth(self):
        self.assertEqual([], ss.check_dependencies_reach_only_known_kinds())
        self.assertEqual([], ss.check_every_dependency_field_is_declared())
        self.assertEqual([], ss.check_no_non_provisional_scenario_is_reachable())

        original = dict(ss.RECORD_KINDS["capacity_ladder"])
        original_delay = dict(ss.RECORD_KINDS["delay_distribution"])
        try:
            ss.RECORD_KINDS["capacity_ladder"]["exists"] = True
            ss.RECORD_KINDS["delay_distribution"]["exists"] = True
            problems = ss.check_no_non_provisional_scenario_is_reachable()
            self.assertTrue(
                any("non-provisional scenario is writable" in p
                    for p in problems), problems)
        finally:
            ss.RECORD_KINDS["capacity_ladder"] = original
            ss.RECORD_KINDS["delay_distribution"] = original_delay

    def test_no_missing_record_carries_a_value(self):
        """No invented numbers: a record nobody has measured has no figure.

        The failure this guards against is a placeholder value sitting beside
        `exists: false` and being read later as the measurement. Every block
        for a missing record is prose plus the flag, and nothing numeric.
        """
        for kind, block in load(ss.ARTIFACT)["record_kinds"].items():
            if block["exists"]:
                continue
            for key, value in block.items():
                if key == "exists":
                    continue
                self.assertNotIsInstance(
                    value, (int, float),
                    "%s.%s carries the number %r beside `exists: false`"
                    % (kind, key, value))


# ---------------------------------------------------------------------------
# The reconstruction chain, against hand-computed answers
# ---------------------------------------------------------------------------

class Reconstruction(unittest.TestCase):

    def test_reaggregation_sums_and_never_averages(self):
        values = [1, 2, 3, 4, 5, 6]
        self.assertEqual([6, 15], ss.reaggregate(values, 3))
        self.assertEqual([3, 7, 11], ss.reaggregate(values, 2))
        self.assertEqual(values, ss.reaggregate(values, 1))
        # The averaging answer would be [2.0, 5.0]; assert which one wins.
        self.assertNotEqual([2, 5], ss.reaggregate(values, 3))

    def test_a_remainder_is_refused_rather_than_dropped(self):
        with self.assertRaises(ss.Refusal) as caught:
            ss.reaggregate([1, 2, 3, 4, 5], 2)
        self.assertEqual("source_counts_length_disagrees_with_the_window",
                         caught.exception.key)

    def test_a_finer_target_is_refused_outright(self):
        with self.assertRaises(ss.Refusal) as caught:
            ss.reaggregate([1, 2, 3], 0)
        self.assertEqual("target_bucket_width_finer_than_the_native_width",
                         caught.exception.key)

    def test_the_anchor_floors_and_the_alternative_would_differ(self):
        """Which alternative wins, not merely that it is repeatable."""
        aggregated = [100, 280, 380, 561, 800, 1005, 200]
        got = ss.anchor_to_capacity_units(aggregated, 1000, 300, 1)
        self.assertEqual([333, 933, 1266, 1870, 2666, 3350, 666], got)
        round_half_up = [(a * 1000 * 2 + 300) // (300 * 2) for a in aggregated]
        self.assertEqual([333, 933, 1267, 1870, 2667, 3350, 667], round_half_up)
        self.assertNotEqual(round_half_up, got,
                            "floor and round-half-up must differ somewhere in "
                            "this fixture, or the declared rounding rule is "
                            "pinned by nothing")

    def test_the_anchor_is_an_exact_rational(self):
        self.assertEqual([2500], ss.anchor_to_capacity_units([500], 1000, 200, 1))
        self.assertEqual([5000], ss.anchor_to_capacity_units([500], 1000, 200, 2))
        with self.assertRaises(ss.Refusal) as caught:
            ss.anchor_to_capacity_units([1], 1000, 0, 1)
        self.assertEqual("anchor_is_not_a_positive_rational",
                         caught.exception.key)

    def test_a_committed_series_is_rebuilt_byte_identically_from_the_file(self):
        """Delete the committed series and recompute it from the raw counts."""
        for name in _accepted_names():
            doc = golden(name)
            committed = doc["demand"]["values"]
            stripped = copy.deepcopy(doc)
            stripped["demand"]["values"] = []
            stripped["demand"]["values"] = ss.recompute_series(stripped)
            self.assertEqual(committed, stripped["demand"]["values"], name)
            self.assertEqual(
                json.dumps(committed), json.dumps(stripped["demand"]["values"]),
                "%s: the rebuilt series is not byte-identical" % name)

    def test_changing_one_raw_count_refuses(self):
        for name in _accepted_names():
            doc = golden(name)
            doc["source_counts"]["values"][0] += 1
            restamp(doc)
            with self.assertRaises(ss.Refusal) as caught:
                validate(doc, os.path.join(GOLDEN, name))
            self.assertEqual(
                "recomputed_series_disagrees_with_the_committed_series",
                caught.exception.key, name)
            self.assertIn("bucket 0", str(caught.exception))

    def test_the_self_containment_check_opens_nothing_under_datasets(self):
        """The gate must stay green on a checkout with no archive.

        Asserted rather than assumed about the environment: the author's own
        checkout HOLDS the archive, so `the file is not there` would pass here
        and fail to prove anything. Instead every accepted vector is validated
        with `open` replaced by one that refuses any path under `Datasets/`.
        If any validation stage read the archive, this fails.
        """
        datasets = os.path.join(REPO_ROOT, "Datasets") + os.sep
        real_open = builtins.open
        opened = []

        def guarded(path, *args, **kwargs):
            if str(path).startswith(datasets):
                raise AssertionError(
                    "validation opened %s. The archive is an audit path and "
                    "only --audit may read it" % path)
            opened.append(str(path))
            return real_open(path, *args, **kwargs)

        builtins.open = guarded
        try:
            for name in _accepted_names():
                validate(golden(name), os.path.join(GOLDEN, name))
        finally:
            builtins.open = real_open
        self.assertTrue(os.path.isdir(datasets),
                        "this checkout has no Datasets/ directory at all, so "
                        "the guard above had nothing to guard against")

    def test_recompute_series_never_reads_the_committed_series(self):
        """A recomputation that peeked would agree with anything."""
        doc = golden(_accepted_names()[0])
        doc["demand"]["values"] = [0] * len(doc["demand"]["values"])
        rebuilt = ss.recompute_series(doc)
        self.assertNotEqual(doc["demand"]["values"], rebuilt)


# ---------------------------------------------------------------------------
# Version handling and ordering
# ---------------------------------------------------------------------------

class VersionHandling(unittest.TestCase):

    def test_an_unknown_version_is_refused_with_nothing_else_interpreted(self):
        doc = {"scenario_schema_version": 99, "demand": "not even an object",
               "registration": {"content_sha256": "nonsense"}}
        with self.assertRaises(ss.Refusal) as caught:
            validate(doc, "/tmp/x.json")
        self.assertEqual("unknown_scenario_schema_version",
                         caught.exception.key)

    def test_a_missing_version_is_a_different_refusal(self):
        with self.assertRaises(ss.Refusal) as caught:
            validate({"demand": {}}, "/tmp/x.json")
        self.assertEqual("missing_scenario_schema_version",
                         caught.exception.key)

    def test_the_version_is_checked_before_the_content_hash(self):
        doc = golden(_accepted_names()[0])
        doc["scenario_schema_version"] = 99
        with self.assertRaises(ss.Refusal) as caught:
            validate(doc, os.path.join(GOLDEN, _accepted_names()[0]))
        self.assertEqual("unknown_scenario_schema_version",
                         caught.exception.key,
                         "the mutation also broke the content hash; the "
                         "version must be refused first")

    def test_the_coverage_gap_is_refused_before_any_annotation_is_read(self):
        name = _accepted_names()[0]
        doc = golden(name)
        doc["provenance"]["coverage"]["gap_buckets"] = 1
        doc["longest_static_run"]["buckets"] = 999
        doc["segment_labels"] = ["nonsense"] * len(doc["segment_labels"])
        restamp(doc)
        with self.assertRaises(ss.Refusal) as caught:
            validate(doc, os.path.join(GOLDEN, name))
        self.assertEqual("window_spans_a_coverage_gap", caught.exception.key,
                         "two annotations are also broken; the coverage gap "
                         "must be refused before either is read")

    def test_the_declared_order_matches_the_order_the_tool_runs(self):
        stages = [stage for stage, _why in ss.VALIDATION_ORDER]
        self.assertEqual("schema_version", stages[0])
        self.assertLess(stages.index("coverage"),
                        stages.index("discriminability"))
        self.assertLess(stages.index("reconstruction"), stages.index("bands"))
        self.assertLess(stages.index("bands"),
                        stages.index("required_replicas"))


# ---------------------------------------------------------------------------
# Units to replicas
# ---------------------------------------------------------------------------

class BandLookup(unittest.TestCase):

    EDGES = [0, 1000, 1870, 2640, 3350]

    def test_a_value_on_an_edge_takes_the_higher_count(self):
        """Which alternative wins: the half-open convention, pinned."""
        self.assertEqual([3], ss.required_replicas_by_lookup([1870], self.EDGES))
        self.assertEqual([2], ss.required_replicas_by_lookup([1000], self.EDGES))
        self.assertEqual([2], ss.required_replicas_by_lookup([1869], self.EDGES))
        closed_upper = [sum(1 for e in self.EDGES if e < 1870) or 1]
        self.assertEqual([2], closed_upper,
                         "a closed-upper reading answers 2 where the declared "
                         "convention answers 3; that is the one-replica "
                         "disagreement this convention exists to settle")

    def test_two_independent_readers_of_the_rule_agree_on_an_edge(self):
        """The rule read back off the artifact, applied by hand."""
        rule = load(ss.ARTIFACT)["band_lookup"]
        self.assertEqual("[lower, upper)", rule["interval"])
        by_hand = len([e for e in self.EDGES if e <= 1870])
        self.assertEqual(3, by_hand)
        self.assertEqual([by_hand],
                         ss.required_replicas_by_lookup([1870], self.EDGES))

    def test_the_multiplication_is_a_different_answer(self):
        demand = [900, 1900, 2000, 2600, 2700, 3400]
        lookup = ss.required_replicas_by_lookup(demand, self.EDGES)
        multiplied = ss.required_replicas_by_multiplication(demand, 1000)
        self.assertEqual([1, 3, 3, 3, 4, 5], lookup)
        self.assertEqual([1, 2, 2, 3, 3, 4], multiplied)
        self.assertNotEqual(lookup, multiplied)

    def test_the_top_band_is_unbounded_and_is_the_ceiling(self):
        self.assertEqual([5, 5], ss.required_replicas_by_lookup(
            [3350, 99999], self.EDGES))

    def test_longest_static_run_is_the_longest_and_not_the_last(self):
        self.assertEqual(4, ss.longest_static_run([1, 3, 3, 3, 3, 4, 4, 1]))
        self.assertEqual(3, ss.longest_static_run([2, 2, 2, 1, 1]))
        self.assertEqual(1, ss.longest_static_run([1, 2, 3]))
        self.assertEqual(0, ss.longest_static_run([]))

    def test_plateaus_and_change_points_are_the_series_own(self):
        required = [1, 3, 3, 1]
        self.assertEqual([1, 3], ss.change_points_of(required))
        self.assertEqual(
            [{"first_bucket_index": 0, "last_bucket_index": 0,
              "required_replicas": 1},
             {"first_bucket_index": 1, "last_bucket_index": 2,
              "required_replicas": 3},
             {"first_bucket_index": 3, "last_bucket_index": 3,
              "required_replicas": 1}],
            ss.plateaus_of(required),
            "two runs at the same level separated by another must not be "
            "merged into one plateau")


# ---------------------------------------------------------------------------
# The discriminability block
# ---------------------------------------------------------------------------

class Discriminability(unittest.TestCase):

    def test_occupancy_is_exact_bucket_counts(self):
        occupancy = ss.band_occupancy_of([1, 3, 3, 5], 5)
        self.assertEqual({"1": 1, "3": 2, "5": 1},
                         occupancy["buckets_by_required_replicas"])
        self.assertEqual(1, occupancy["saturated_buckets"])
        self.assertEqual(4, occupancy["total_buckets"])
        self.assertEqual(
            4, sum(occupancy["buckets_by_required_replicas"].values()))

    def test_saturation_is_read_against_the_ceiling_not_a_threshold(self):
        self.assertEqual([None, "saturated"],
                         ss.segment_labels_of([4, 5], 5))
        self.assertEqual([None, None], ss.segment_labels_of([4, 5], 6))

    def test_the_trackable_split_is_deliberately_not_computed(self):
        labels = ss.segment_labels_of([1, 2, 3], 5)
        self.assertEqual([None, None, None], labels,
                         "a guessed `trackable` label would be a threshold "
                         "entering from nowhere; the validator returns None "
                         "and the dependency on the delay record is declared "
                         "instead")
        self.assertIn("does not exist", ss.WHAT_THE_VALIDATOR_CANNOT_CHECK)


# ---------------------------------------------------------------------------
# Provisionality, derived
# ---------------------------------------------------------------------------

class DerivedProvisionality(unittest.TestCase):

    def setUp(self):
        self.name = _accepted_names()[0]
        self.path = os.path.join(GOLDEN, self.name)

    def test_the_derivation_is_not_vacuous(self):
        """It reaches records that DO resolve as well as ones that do not.

        If every declared dependency were on a missing record, `provisional`
        would be a constant and the derivation would measure nothing.
        """
        derived = ss.derive_dependencies(golden(self.name))
        self.assertIn("characterization", derived["required"])
        self.assertIn("family_vocabulary", derived["required"])
        self.assertNotIn("characterization", derived["unresolved"])
        self.assertEqual(["capacity_ladder", "delay_distribution"],
                         derived["unresolved"])
        self.assertTrue(derived["provisional"])

    def test_the_omission_attack_fails_naming_the_field(self):
        """A file that simply does not name the capacity ladder.

        No flag is changed and no field is removed: the dependency entry is
        deleted from the carried list, which is exactly the edit that would
        make a list-trusting validator report a clean, final scenario.
        """
        doc = golden(self.name)
        doc["awaiting"] = [e for e in doc["awaiting"]
                           if e["kind"] != "capacity_ladder"]
        restamp(doc)
        with self.assertRaises(ss.Refusal) as caught:
            validate(doc, self.path)
        self.assertEqual("dependency_list_omits_a_structurally_required_record",
                         caught.exception.key)
        message = str(caught.exception)
        self.assertIn("capacity_ladder", message)
        self.assertIn("required_replicas", message)
        self.assertIn("replica_bands", message)

    def test_the_omission_attack_fails_for_the_delay_record_too(self):
        doc = golden(self.name)
        doc["awaiting"] = [e for e in doc["awaiting"]
                           if e["kind"] != "delay_distribution"]
        restamp(doc)
        with self.assertRaises(ss.Refusal) as caught:
            validate(doc, self.path)
        self.assertEqual("dependency_list_omits_a_structurally_required_record",
                         caught.exception.key)
        self.assertIn("segment_labels", str(caught.exception))

    def test_no_path_yields_a_non_provisional_scenario(self):
        """Including the path of simply not naming the record."""
        attempts = (
            ("the flag alone", lambda d: d.update({"provisional": False})),
            ("the flag and an emptied list",
             lambda d: d.update({"provisional": False, "awaiting": []})),
            ("the flag and the list dropped",
             lambda d: (d.update({"provisional": False}), d.pop("awaiting"))),
            ("marking the fixture resolved",
             lambda d: d["replica_bands"]["derived_from"].update(
                 {"fixture": False})),
        )
        for label, mutate in attempts:
            doc = golden(self.name)
            mutate(doc)
            restamp(doc)
            with self.assertRaises(ss.Refusal) as caught:
                validate(doc, self.path)
            self.assertIn(
                caught.exception.key,
                ("provisional_flag_claims_final_while_a_required_record_is_"
                 "absent",
                 "derived_from_claims_a_record_that_does_not_exist"),
                "%s produced %s" % (label, caught.exception.key))

    def test_an_existing_but_wrong_record_path_does_not_resolve(self):
        for offered in ("calibration/thresholds/go.yaml",
                        "probe/runs/matrix-20261214T142353Z.json"):
            self.assertTrue(
                os.path.exists(os.path.join(BENCHMARK, offered.split("*")[0]))
                or "*" in offered,
                "%s does not exist, so this case does not prove that an "
                "EXISTING path fails to resolve" % offered)
            doc = golden(self.name)
            for entry in doc["awaiting"]:
                if entry["kind"] == "capacity_ladder":
                    entry["record_path"] = offered
            restamp(doc)
            with self.assertRaises(ss.Refusal) as caught:
                validate(doc, self.path)
            self.assertEqual("a_path_that_opens_is_not_a_record_that_resolves",
                             caught.exception.key)
            self.assertIn(offered, str(caught.exception))

    def test_the_thresholds_file_really_is_on_disk(self):
        """The wrong-record case is only a case if the path opens."""
        self.assertTrue(os.path.exists(os.path.join(
            BENCHMARK, "calibration", "thresholds", "go.yaml")))

    def test_shedding_a_field_cannot_shed_the_dependency(self):
        for field in ss.DISCRIMINABILITY_FIELDS:
            doc = golden(self.name)
            doc.pop(field)
            restamp(doc)
            with self.assertRaises(ss.Refusal) as caught:
                validate(doc, self.path)
            self.assertEqual("missing_discriminability_block",
                             caught.exception.key, field)

    def test_a_null_field_still_carries_its_dependency(self):
        """Presence, not truthiness: a null must not shed a record."""
        doc = golden(self.name)
        doc["segment_labels"] = None
        self.assertIn("delay_distribution",
                      ss.derive_dependencies(doc)["unresolved"])

    def test_the_flag_is_compared_in_both_directions(self):
        derived = {"required": {}, "unresolved": [], "provisional": False}
        with self.assertRaises(ss.Refusal) as caught:
            ss.check_carried_dependencies({"provisional": True,
                                           "awaiting": []}, derived)
        self.assertEqual("provisional_flag_claims_provisional_while_every_"
                         "required_record_resolves", caught.exception.key)


# ---------------------------------------------------------------------------
# The golden vectors against the hand-written manifest
# ---------------------------------------------------------------------------

def _manifest():
    return Fixtures.state()["manifest"]


def _accepted_names():
    return [v["file"] for v in _manifest()["accepted"]]


class GoldenVectors(unittest.TestCase):

    def setUp(self):
        self.manifest = _manifest()

    def test_the_manifest_and_the_directory_describe_the_same_set(self):
        on_disk = {n for n in os.listdir(GOLDEN)
                   if n.endswith(".json") and n != "expected.json"}
        named = {v["file"] for v in self.manifest["accepted"]} | \
                {v["file"] for v in self.manifest["refused"]}
        self.assertEqual(set(), on_disk - named,
                         "vector files with no hand-written expectation: %s"
                         % sorted(on_disk - named))
        self.assertEqual(set(), named - on_disk,
                         "the manifest names vectors that are not committed: "
                         "%s" % sorted(named - on_disk))

    def test_every_vector_file_follows_the_declared_naming_convention(self):
        for name in os.listdir(GOLDEN):
            if not name.endswith(".json") or name == "expected.json":
                continue
            self.assertTrue(name.startswith(("accept-", "refuse-")), name)

    def test_the_accepted_vectors_validate(self):
        for vector in self.manifest["accepted"]:
            result = validate(golden(vector["file"]),
                              os.path.join(GOLDEN, vector["file"]))
            self.assertTrue(result["provisional"], vector["file"])

    def test_the_accepted_vectors_match_the_hand_written_quantities(self):
        for vector in self.manifest["accepted"]:
            name = vector["file"]
            doc = golden(name)
            result = validate(doc, os.path.join(GOLDEN, name))
            self.assertEqual(vector["demand_capacity_units"],
                             doc["demand"]["values"], name)
            self.assertEqual(vector["required_replicas"],
                             result["required_replicas"], name)
            self.assertEqual(vector["a_multiplication_would_have_answered"],
                             result["a_multiplication_would_have_answered"],
                             name)
            self.assertEqual(vector["band_occupancy"],
                             result["band_occupancy"], name)
            self.assertEqual(vector["longest_static_run_buckets"],
                             result["longest_static_run_buckets"], name)
            self.assertEqual(vector["change_point_bucket_indices"],
                             doc["annotations"]["change_point_bucket_indices"],
                             name)
            self.assertEqual(vector["content_sha256"],
                             result["content_sha256"], name)
            self.assertEqual(sorted(vector["awaiting"]),
                             result["unresolved_records"], name)
            self.assertEqual(vector["observation_interval_seconds"],
                             doc["observation_interval_seconds"], name)
            self.assertEqual(vector["aggregated_source_counts"],
                             ss.reaggregate(doc["source_counts"]["values"],
                                            vector["reaggregation_factor"]),
                             name)

    def test_the_refusal_vectors_refuse_with_the_hand_written_key(self):
        for vector in self.manifest["refused"]:
            name = vector["file"]
            path = vector.get("validate_as_path") or os.path.join(GOLDEN, name)
            with self.assertRaises(ss.Refusal) as caught:
                validate(golden(name), path)
            self.assertEqual(vector["refusal_key"], caught.exception.key, name)

    def test_every_refusal_key_the_manifest_names_is_a_declared_one(self):
        for vector in self.manifest["refused"]:
            self.assertIn(vector["refusal_key"], ss.REFUSAL_KEYS,
                          vector["file"])
        for row in self.manifest["rows_with_no_file_of_their_own"]:
            if "refusal_key" in row:
                self.assertIn(row["refusal_key"], ss.REFUSAL_KEYS)

    def test_the_fixture_rule_is_checked_on_the_path_as_well_as_the_flag(self):
        """The same file: accepted in golden/, refused at a corpus path."""
        name = "refuse-fixture-table-outside-golden.json"
        doc = golden(name)
        accepted = validate(doc, os.path.join(GOLDEN, name))
        self.assertTrue(accepted["provisional"])
        with self.assertRaises(ss.Refusal) as caught:
            validate(golden(name),
                     "profiles/scenarios/tuning/worldcup98--day-10360--"
                     "895104000.json")
        self.assertEqual(
            "fixture_capacity_table_outside_the_golden_vector_directory",
            caught.exception.key)

    def test_a_directory_merely_named_golden_does_not_admit_a_fixture(self):
        """The path half binds to THIS component's directory, not to a name.

        A name test would admit a fixture table from any `golden/` anywhere on
        the filesystem, which is not Decision C's path half at all.
        """
        name = "refuse-fixture-table-outside-golden.json"
        impostor = os.path.join(tempfile.mkdtemp(), "golden")
        os.makedirs(impostor)
        self.addCleanup(shutil.rmtree, os.path.dirname(impostor))
        self.assertTrue(ss.under_golden_directory(os.path.join(GOLDEN, name)))
        self.assertFalse(ss.under_golden_directory(
            os.path.join(impostor, name)))
        with self.assertRaises(ss.Refusal) as caught:
            validate(golden(name), os.path.join(impostor, name))
        self.assertEqual(
            "fixture_capacity_table_outside_the_golden_vector_directory",
            caught.exception.key)

    def test_the_pairing_check_is_on_without_a_caller_asking_for_it(self):
        """A check a caller must remember to switch on is a check 9.6 imports without."""
        doc = golden("refuse-schema-hash-mismatch.json")
        state = Fixtures.state()
        with self.assertRaises(ss.Refusal) as caught:
            ss.validate(doc,
                        os.path.join(GOLDEN,
                                     "refuse-schema-hash-mismatch.json"),
                        records=state["records"],
                        vocabulary=state["vocabulary"])
        self.assertEqual("scenario_schema_content_hash_mismatch",
                         caught.exception.key)
        self.assertEqual(state["schema_hash"], ss.committed_schema_hash())

    def test_every_golden_vector_carries_its_own_correct_hash(self):
        for name in os.listdir(GOLDEN):
            if not name.endswith(".json") or name == "expected.json":
                continue
            doc = golden(name)
            if name == "refuse-edited-after-registration.json":
                self.assertNotEqual(doc["registration"]["content_sha256"],
                                    ss.scenario_content_hash(doc),
                                    "this vector exists to carry a wrong hash")
                continue
            if "scenario_schema_version" not in doc:
                continue
            self.assertEqual(doc["registration"]["content_sha256"],
                             ss.scenario_content_hash(doc), name)

    def test_every_vector_records_the_committed_schema_hash(self):
        expected = Fixtures.state()["schema_hash"]
        for name in os.listdir(GOLDEN):
            if not name.endswith(".json") or name == "expected.json":
                continue
            if name == "refuse-schema-hash-mismatch.json":
                continue
            doc = golden(name)
            self.assertEqual(
                expected,
                doc["registration"]["scenario_schema_content_sha256"],
                "%s records a schema hash that is not the committed schema's. "
                "Re-stamp the vectors and update expected.json's transcribed "
                "hashes in the same change" % name)

    def test_every_vector_is_built_on_a_flagged_and_reasoned_fixture(self):
        for name in os.listdir(GOLDEN):
            if not name.endswith(".json") or name == "expected.json":
                continue
            doc = golden(name)
            block = (doc.get("replica_bands") or {}).get("derived_from") or {}
            if name == "refuse-band-table-not-flagged-fixture.json":
                self.assertFalse(block.get("fixture"))
                continue
            if name == "refuse-fixture-table-without-a-reason.json":
                self.assertTrue(block.get("fixture"))
                self.assertNotIn("fixture_reason", block)
                continue
            self.assertTrue(block.get("fixture"), name)
            self.assertIn("not a capacity", block.get("fixture_reason", ""),
                          "%s's fixture reason must say what it is not" % name)

    def test_the_manifest_covers_every_row_of_the_matrix(self):
        """Every declared refusal key is exercised by some vector or row."""
        exercised = {v["refusal_key"] for v in self.manifest["refused"]}
        exercised |= {r["refusal_key"] for r in
                      self.manifest["rows_with_no_file_of_their_own"]
                      if "refusal_key" in r}
        # Keys reachable only from a malformed call rather than from a file a
        # window-cutting tool could produce; each is named so the exemption is
        # a decision on the record.
        structural_only = {
            "malformed_scenario_file",
            "missing_required_field",
            "band_edges_are_not_ascending_from_zero",
            "replica_bounds_disagree_with_the_band_table",
            "initial_replicas_outside_the_declared_bounds",
            "segment_labels_length_disagrees_with_the_series",
            "source_counts_length_disagrees_with_the_window",
            "target_bucket_width_is_not_a_whole_multiple_of_the_native_width",
            "split_axis_contradicts_the_vocabulary",
            "provisional_flag_claims_provisional_while_every_required_record_"
            "resolves",
            "audit_requires_the_archive",
        }
        self.assertEqual(11, len(structural_only),
                         "the exemption list changed size; the story record "
                         "states how many refusals have no vector of their "
                         "own and must be corrected with it")
        missing = set(ss.REFUSAL_KEYS) - exercised - structural_only
        self.assertEqual(set(), missing,
                         "declared refusals no vector exercises: %s"
                         % sorted(missing))
        self.assertEqual(set(), structural_only - set(ss.REFUSAL_KEYS),
                         "the exemption list names a refusal the tool no "
                         "longer declares")

    def test_the_structurally_exempt_refusals_are_still_reachable(self):
        """An exemption from the vector set is not an exemption from testing."""
        name = _accepted_names()[0]
        path = os.path.join(GOLDEN, name)
        cases = (
            ("malformed_scenario_file", lambda d: "not an object"),
            ("band_edges_are_not_ascending_from_zero",
             lambda d: _set(d, "replica_bands", "edges", [0, 1870, 1000])),
            ("replica_bounds_disagree_with_the_band_table",
             lambda d: _set(d, "replica_bounds", "maximum", 9)),
            ("initial_replicas_outside_the_declared_bounds",
             lambda d: d.update({"initial_replicas": 99})),
            ("segment_labels_length_disagrees_with_the_series",
             lambda d: d.update({"segment_labels": d["segment_labels"][:-1]})),
            ("split_axis_contradicts_the_vocabulary",
             lambda d: _set(d["provenance"], "split_axis", "form", "entity")),
        )
        for key, mutate in cases:
            doc = golden(name)
            mutated = mutate(doc)
            if mutated is not None:
                doc = mutated
            if isinstance(doc, dict):
                restamp(doc)
            with self.assertRaises(ss.Refusal) as caught:
                validate(doc, path)
            self.assertEqual(key, caught.exception.key, key)

    def test_a_width_that_is_not_a_whole_multiple_of_the_native_one_refuses(self):
        """Coarser than native, and misaligned: a third, distinct refusal."""
        name = "refuse-target-width-finer-than-native.json"
        doc = golden(name)
        doc["observation_interval_seconds"] = 5400
        doc["window_span_seconds"] = 16200
        doc["reaggregation"]["target_bucket_seconds"] = 5400
        window = doc["provenance"]["window"]
        window["span_seconds"] = 16200
        window["last_bucket_epoch_utc"] = \
            window["first_bucket_epoch_utc"] + 10800
        restamp(doc)
        with self.assertRaises(ss.Refusal) as caught:
            validate(doc, os.path.join(GOLDEN, name))
        self.assertEqual(
            "target_bucket_width_is_not_a_whole_multiple_of_the_native_width",
            caught.exception.key)


def _set(doc, block, field, value):
    doc[block][field] = value
    return None


class TheVectorSetDiscriminates(unittest.TestCase):
    """Coverage of the matrix is not enough; the set must grade."""

    def test_a_ceil_units_validator_fails_at_least_one_accepted_vector(self):
        failures = []
        for name in _accepted_names():
            doc = golden(name)
            wrong = ss.required_replicas_by_multiplication(
                doc["demand"]["values"], doc["demand"]["scale"])
            if doc["required_replicas"] != wrong:
                failures.append(name)
        self.assertTrue(
            failures,
            "every accepted vector's demand sits where a band lookup and a "
            "ceil(units) multiplication agree, so both implementations pass "
            "the whole set and the band-lookup row is an existence test")
        self.assertEqual(sorted(_accepted_names()), sorted(failures),
                         "every accepted vector should discriminate; the ones "
                         "that do not are %s"
                         % sorted(set(_accepted_names()) - set(failures)))

    def test_the_manifest_records_what_the_wrong_implementation_answers(self):
        for vector in _manifest()["accepted"]:
            self.assertTrue(vector["the_two_differ_at_buckets"],
                            "%s records no disagreeing bucket" %
                            vector["file"])
            doc = golden(vector["file"])
            differ = [i for i, (a, b) in enumerate(zip(
                doc["required_replicas"],
                vector["a_multiplication_would_have_answered"])) if a != b]
            self.assertEqual(vector["the_two_differ_at_buckets"], differ,
                             vector["file"])

    def test_a_vector_sits_exactly_on_an_edge(self):
        found = []
        for name in _accepted_names():
            doc = golden(name)
            edges = set(doc["replica_bands"]["edges"])
            if any(v in edges for v in doc["demand"]["values"]):
                found.append(name)
        self.assertTrue(found, "no accepted vector places a demand value "
                               "exactly on a band edge, so the interval "
                               "convention is pinned by nothing")

    def test_a_vector_sits_in_the_gap_between_an_edge_and_the_integer(self):
        found = []
        for name in _accepted_names():
            doc = golden(name)
            scale = doc["demand"]["scale"]
            edges = doc["replica_bands"]["edges"]
            for value in doc["demand"]["values"]:
                lookup = ss.required_replicas_by_lookup([value], edges)[0]
                if lookup != ss.required_replicas_by_multiplication(
                        [value], scale)[0] and value % scale:
                    found.append((name, value))
        self.assertTrue(found, "no accepted vector's demand falls in the gap "
                               "between a band edge and the integer")

    def test_a_refusal_vector_is_the_file_a_multiplication_would_produce(self):
        doc = golden("refuse-required-replicas-is-the-ceiling-series.json")
        self.assertEqual(
            ss.required_replicas_by_multiplication(doc["demand"]["values"],
                                                   doc["demand"]["scale"]),
            doc["required_replicas"],
            "this vector must carry exactly the ceil(units) series, or it is "
            "not the file a multiplication would have produced")


# ---------------------------------------------------------------------------
# Upstream artifacts: the declared paths RESOLVE
# ---------------------------------------------------------------------------

class UpstreamArtifacts(unittest.TestCase):

    def setUp(self):
        self.state = Fixtures.state()

    def test_every_declared_record_path_resolves_in_a_committed_record(self):
        problems = ss.check_declared_paths_resolve(self.state["records"],
                                                   self.state["vocabulary"])
        self.assertEqual([], problems, "\n".join(problems))

    def test_each_path_the_validator_reads_resolves_in_at_least_one_record(self):
        paths = ("source.read", "source.regenerated_by",
                 "resolution.native_bucket_seconds",
                 "resolution.interpolation_limit")
        for dotted in paths:
            resolving = [key for key, record in self.state["records"].items()
                         if ss.has_path(record, dotted)]
            self.assertTrue(resolving,
                            "the declared path %r resolves in no committed "
                            "characterization record" % dotted)

    def test_the_interpolation_limit_resolves_non_null_somewhere(self):
        """A declared path that is null everywhere gates nothing."""
        non_null = [key for key, record in self.state["records"].items()
                    if ss.dig(record, "resolution.interpolation_limit")
                    is not None]
        self.assertTrue(non_null,
                        "no committed record carries a non-null interpolation "
                        "limit, so the coarser-source refusal is unreachable")

    def test_every_coarse_records_limit_sentence_names_its_own_native_width(self):
        """The validator substitutes the native width for the record's prose.

        The record carries its interpolation limit as a SENTENCE; the
        validator reads presence and then requires the window to declare that
        source's native bucket width. That substitution is only sound while
        every such sentence really names that width, and nothing but this
        asserts it. A record whose sentence named a different width would make
        the refusal message say something the record does not.
        """
        coarse = []
        for key, record in self.state["records"].items():
            limit = ss.dig(record, "resolution.interpolation_limit")
            if limit is None:
                continue
            coarse.append(key)
            native = ss.dig(record, "resolution.native_bucket_seconds")
            self.assertIsNotNone(native, key)
            self.assertIn("%d s" % native, limit,
                          "%s's interpolation-limit sentence does not name "
                          "its own native width of %d s, which is the figure "
                          "the validator substitutes for it: %r"
                          % (key, native, limit))
        self.assertTrue(coarse,
                        "no committed record declares an interpolation limit, "
                        "so this assertion covers nothing")

    def test_the_declared_behaviour_labels_are_the_vocabularys_ten(self):
        declared = load(ss.ARTIFACT)["behaviour_labels"]
        self.assertEqual(10, len(declared))
        self.assertEqual(list(ss.family_names(self.state["vocabulary"])),
                         declared)

    def test_the_recorded_vocabulary_and_criteria_hashes_are_the_committed_ones(self):
        artifact = load(ss.ARTIFACT)
        self.assertEqual(
            load(ss.VOCABULARY)["registration"]["content_sha256"],
            artifact["vocabulary_content_sha256"])
        self.assertEqual(
            load(ss.CRITERIA)["registration"]["content_sha256"],
            artifact["criteria_content_sha256"])

    def test_every_axis_form_the_validator_branches_on_is_in_the_table(self):
        forms = {row["axis"] for row in
                 self.state["vocabulary"]["split_axis"]["per_trace"]}
        self.assertIn("day", forms)
        self.assertIn("none", forms)
        self.assertTrue(forms <= {"day", "day_file", "entity", "none"}, forms)

    def test_a_vectors_trace_key_resolves_and_its_record_hash_matches(self):
        for name in _accepted_names():
            doc = golden(name)
            key = doc["provenance"]["trace_key"]
            self.assertIn(key, self.state["records"], name)
            # Relocated 2026-12-23: the upstream-artifact hashes live in
            # `registration`, outside the hashed body, so an upstream
            # revision no longer rewrites every vector's own content hash.
            self.assertEqual(
                ss.sha256_of(self.state["records"][key]),
                doc["registration"]["characterization_record_sha256"], name)
            self.assertNotIn(
                "characterization_record_sha256", doc["provenance"],
                "%s still carries the hash in the pre-relocation place, "
                "where nothing reads it" % name)
            self.assertTrue(os.path.exists(os.path.join(
                HERE, doc["provenance"]["characterization_record"])), name)


# ---------------------------------------------------------------------------
# The comparison helper, the audit, and the naming convention
# ---------------------------------------------------------------------------

class HelpersAndConventions(unittest.TestCase):

    def test_scenarios_at_different_intervals_are_not_pooled(self):
        docs = [golden(n) for n in _accepted_names()]
        intervals = {d["observation_interval_seconds"] for d in docs}
        self.assertGreater(len(intervals), 1,
                           "the accepted vectors all share one interval, so "
                           "this case cannot show the helper refuses")
        with self.assertRaises(ss.Refusal) as caught:
            ss.refuse_to_pool(docs)
        self.assertEqual("incomparable_observation_intervals",
                         caught.exception.key)

    def test_scenarios_at_one_interval_are_pooled(self):
        """A helper that refuses every pair is no helper."""
        same = [d for d in (golden(n) for n in _accepted_names())
                if d["observation_interval_seconds"] == 10]
        self.assertGreater(len(same), 1)
        self.assertEqual(10, ss.refuse_to_pool(same))

    def test_the_audit_comparison_names_the_first_disagreeing_bucket(self):
        doc = golden(_accepted_names()[0])
        recut = list(doc["source_counts"]["values"])
        self.assertEqual(len(recut), ss.audit_raw_counts(doc, recut))
        recut[7] += 1
        recut[19] += 1
        with self.assertRaises(ss.Refusal) as caught:
            ss.audit_raw_counts(doc, recut)
        self.assertEqual("audit_raw_counts_disagree_with_the_source",
                         caught.exception.key)
        self.assertIn("raw bucket 7", str(caught.exception))
        self.assertNotIn("raw bucket 19", str(caught.exception))

    def test_the_archive_check_refuses_when_a_named_source_is_absent(self):
        """`audit_requires_the_archive` graded, not merely exempted.

        Split out as a pure helper for the same reason `audit_raw_counts` was:
        the refusal has to be gradeable on a checkout with no archive, and on
        one that happens to have it.
        """
        state = Fixtures.state()
        record = state["records"]["worldcup98"]
        self.assertTrue(ss.dig(record, "source.read"),
                        "this record names no source, so the case below "
                        "cannot distinguish absent from unnamed")
        with self.assertRaises(ss.Refusal) as caught:
            ss.require_archive(record, "/nonexistent-archive-root")
        self.assertEqual("audit_requires_the_archive", caught.exception.key)
        self.assertIn(ss.dig(record, "source.read")[0],
                      str(caught.exception))

    def test_a_record_naming_no_source_is_reported_as_missing_not_present(self):
        """The branch that would otherwise pass as `nothing missing`."""
        state = Fixtures.state()
        record = state["records"]["google-borg"]
        self.assertEqual([], ss.dig(record, "source.read"))
        missing = ss.missing_archive_sources(record, REPO_ROOT)
        self.assertEqual(1, len(missing))
        self.assertIn("names no source", missing[0])
        with self.assertRaises(ss.Refusal) as caught:
            ss.require_archive(record, REPO_ROOT)
        self.assertEqual("audit_requires_the_archive", caught.exception.key)

    def test_the_archive_check_passes_when_the_sources_are_present(self):
        """A check that refuses everything is not a check."""
        state = Fixtures.state()
        record = state["records"]["worldcup98"]
        present = [s for s in ss.dig(record, "source.read")
                   if os.path.exists(os.path.join(REPO_ROOT, s))]
        if len(present) != len(ss.dig(record, "source.read")):
            self.skipTest("this checkout does not hold the archive, so the "
                          "passing direction cannot be shown here")
        self.assertTrue(ss.require_archive(record, REPO_ROOT))

    def test_the_audit_comparison_refuses_a_different_length(self):
        doc = golden(_accepted_names()[0])
        with self.assertRaises(ss.Refusal) as caught:
            ss.audit_raw_counts(doc, doc["source_counts"]["values"][:-1])
        self.assertEqual("audit_raw_counts_disagree_with_the_source",
                         caught.exception.key)

    def test_the_gate_never_passes_audit(self):
        makefile = read(os.path.join(BENCHMARK, "Makefile"))
        self.assertNotIn("--audit", makefile,
                         "the gate must stay runnable on a checkout with no "
                         "archive, and --audit is the only path that reads one")

    def test_the_declared_layout_is_what_the_tool_builds(self):
        self.assertEqual(
            "profiles/scenarios/tuning/worldcup98--day-10360--895104000.json",
            ss.scenario_relative_path("tuning", trace_key="worldcup98",
                                      axis_form="day", axis_unit=10360,
                                      first_bucket=895104000))
        self.assertEqual(
            "profiles/scenarios/held-out/synthetic--burst--7.json",
            ss.scenario_relative_path("held-out", family="burst", seed=7))
        with self.assertRaises(ss.Refusal):
            ss.scenario_relative_path("validation", family="burst", seed=7)

    def test_the_layout_names_both_halves_of_the_identity_key(self):
        """(trace_key, first_bucket) is the tie-break key; both are in the name."""
        path = ss.scenario_relative_path("tuning", trace_key="worldcup98",
                                         axis_form="day", axis_unit=10360,
                                         first_bucket=895104000)
        self.assertIn("worldcup98", path)
        self.assertIn("895104000", path)
        criteria = load(ss.CRITERIA)
        self.assertIn("(trace_key, first_bucket)",
                      criteria["ranking"]["tie_break_rule"])


# ---------------------------------------------------------------------------
# Independence from the runner, and from any generator of the manifest
# ---------------------------------------------------------------------------

class TheCommandLine(unittest.TestCase):
    """One smoke case per flag, asserting the exit code.

    `main()` was reachable only by hand before these: every flag rested on a
    command somebody typed once.
    """

    def test_check_exits_zero_against_the_committed_pair(self):
        self.assertEqual(0, ss.main(["--check"]))

    def test_check_exits_one_on_a_missing_artifact(self):
        self.assertEqual(1, ss.main(
            ["--check", "--artifact", "/nonexistent/scenario-schema.json"]))

    def test_validate_exits_zero_on_an_accepted_vector(self):
        self.assertEqual(0, ss.main(
            ["--validate", os.path.join(GOLDEN, _accepted_names()[0])]))

    def test_validate_exits_one_on_a_refusal_vector(self):
        self.assertEqual(1, ss.main(
            ["--validate",
             os.path.join(GOLDEN, "refuse-unknown-schema-version.json")]))

    def audit_with_root(self, root, name=None):
        """Run `--audit` with the repository root redirected.

        `--audit` is the only path in this component that resolves a path
        under the archive, so a test of it must be able to say WHERE it
        looks. Without that, a machine holding the 31 GB takes a different
        branch from one that does not, and the gate reads the archive.
        """
        name = name or _accepted_names()[0]
        before = ss.REPO_ROOT
        out, err = _io.StringIO(), _io.StringIO()
        ss.REPO_ROOT = root
        try:
            with contextlib.redirect_stdout(out), \
                    contextlib.redirect_stderr(err):
                rc = ss.main(["--audit", os.path.join(GOLDEN, name)])
        finally:
            ss.REPO_ROOT = before
        return rc, out.getvalue(), err.getvalue()

    def test_audit_refuses_by_key_when_the_archive_is_absent(self):
        """The gate's route, pinned by KEY and pointed away from the archive.

        This case used to assert only `rc == 1` against the real repository
        root. Once Story 9.6 made `--audit` a real reader, exit 1 became
        reachable from three branches -- the ImportError guard,
        `audit_requires_the_archive`, and
        `audit_raw_counts_disagree_with_the_source` -- so the bare code said
        nothing about which fired. Worse, on a machine that HOLDS the archive
        the call ran through the re-cut and opened a 14 MB file under
        `Datasets/`, which is the one thing the gate must never do.
        """
        rc, _out, err = self.audit_with_root(self.tmp)
        self.assertEqual(1, rc)
        self.assertIn("audit_requires_the_archive", err)

    def test_audit_reports_agreement_over_a_source_it_can_read(self):
        """The success route: `--audit` must be able to exit 0.

        A refusal that fires on every input is not a gate. Nothing asserted
        that the audit ever AGREES, so restoring the stub it replaced would
        have left the suite green. The source is synthesised under a
        temporary root at the path the record itself names, so this reads no
        archive either.
        """
        name = _accepted_names()[0]
        doc = golden(name)
        record = ss.load_records()[doc["provenance"]["trace_key"]]
        window = doc["provenance"]["window"]
        native = doc["provenance"]["native_bucket_seconds"]
        values = doc["source_counts"]["values"]

        # EVERY source the record names has to exist, not only the series:
        # `require_archive` refuses on any one of them, and worldcup98 names
        # its readme beside its series.
        named = ss.dig(record, "source.read") or []
        series_path = next(p for p in named if p.endswith(".csv"))
        for relative in named:
            target = os.path.join(self.tmp, relative)
            os.makedirs(os.path.dirname(target), exist_ok=True)
            if relative != series_path:
                with open(target, "w", encoding="utf-8") as handle:
                    handle.write("a companion file the record names\n")
                continue
            with open(target, "w", encoding="utf-8") as handle:
                handle.write("epoch_utc,requests\n")
                for offset, value in enumerate(values):
                    handle.write("%d,%d\n"
                                 % (window["first_bucket_epoch_utc"]
                                    + offset * native, value))

        rc, out, err = self.audit_with_root(self.tmp, name)
        self.assertEqual(0, rc, err)
        self.assertIn("%d raw buckets agree" % len(values), out)

    def test_neither_audit_case_opens_anything_under_datasets(self):
        """The regression guard: no gate case may reach the archive.

        `test_the_self_containment_check_opens_nothing_under_datasets` holds
        this line for the reconstruction check. This holds it for the audit,
        which is the one path that is ALLOWED to read the archive and
        therefore the one a test can accidentally let the gate read.
        """
        archive = os.path.join(ss.REPO_ROOT, "Datasets")
        opened = []
        real_open = builtins.open

        def spy(path, *args, **kwargs):
            # The REAL archive only. The synthesised source below sits at the
            # same relative path under a temporary root, and reading that is
            # the point of the case.
            if str(path).startswith(archive):
                opened.append(str(path))
            return real_open(path, *args, **kwargs)

        builtins.open = spy
        try:
            self.test_audit_refuses_by_key_when_the_archive_is_absent()
            self.test_audit_reports_agreement_over_a_source_it_can_read()
        finally:
            builtins.open = real_open
        self.assertEqual([], opened,
                         "a suite case reached the source archive: %s"
                         % ", ".join(opened))

    def test_stamp_rewrites_an_intact_file_and_leaves_it_valid(self):
        name = _accepted_names()[0]
        target = os.path.join(self.tmp, name)
        shutil.copyfile(os.path.join(GOLDEN, name), target)
        before = load(target)["registration"]["content_sha256"]
        self.assertEqual(0, ss.main(["--stamp", target]))
        after = load(target)
        self.assertEqual(before, after["registration"]["content_sha256"])
        self.assertEqual(Fixtures.state()["schema_hash"],
                         after["registration"][
                             "scenario_schema_content_sha256"])

    def test_stamp_refuses_to_bless_a_hand_edited_file(self):
        """--stamp must not be a one-command clearance for content_hash_mismatch.

        The file is edited exactly as `refuse-edited-after-registration.json`
        is, then stamped. If the stamp rewrote the content hash the file would
        validate clean afterwards, and the refusal that vector pins would be
        unreachable in practice.
        """
        name = _accepted_names()[0]
        target = os.path.join(self.tmp, "edited.json")
        doc = golden(name)
        doc["initial_replicas"] = doc["replica_bounds"]["maximum"]
        with open(target, "w", encoding="utf-8") as handle:
            json.dump(doc, handle)
        self.assertEqual(1, ss.main(["--stamp", target]))
        self.assertEqual(doc["registration"]["content_sha256"],
                         load(target)["registration"]["content_sha256"],
                         "--stamp rewrote the hash of an edited file")
        with self.assertRaises(ss.Refusal) as caught:
            validate(load(target), os.path.join(GOLDEN, name))
        self.assertEqual("content_hash_mismatch", caught.exception.key)

    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp)


class Independence(unittest.TestCase):

    def test_the_schemas_field_names_are_disjoint_from_the_runners_tags(self):
        source = read(RUNNER)
        tags = set()
        for match in re.finditer(r'json:"([^"]+)"', source):
            tags.add(match.group(1).split(",")[0])
        self.assertTrue(tags, "no json tags were parsed out of %s" % RUNNER)
        self.assertIn("stages", tags)
        self.assertIn("rate", tags)
        overlap = tags & ss.structural_field_names()
        self.assertEqual(set(), overlap,
                         "the scenario schema and the runner's profile struct "
                         "share the field name(s) %s, so a change to one could "
                         "invalidate the other" % sorted(overlap))

    def test_no_committed_tool_reads_a_path_under_cmd(self):
        for name in COMMITTED_TOOLS:
            source = read(os.path.join(HERE, name))
            for needle in ('"cmd/', "'cmd/", 'cmd", ', '"cmd"'):
                self.assertNotIn(
                    needle, source,
                    "%s references a path under cmd/. No committed tool of "
                    "this component holds such a path and none is excepted -- "
                    "the compiler meets the profile representation through the "
                    "bytes it emits, not by reading the runner's source, and "
                    "only test_compile.py parses that source" % name)

    def test_no_tool_in_the_repository_writes_the_manifest(self):
        result = subprocess.run(
            ["git", "grep", "-l", "expected.json", "--", "Benchmark"],
            cwd=REPO_ROOT, capture_output=True, text=True)
        hits = [h for h in result.stdout.split() if h]
        for hit in hits:
            # test_generate.py (Story 9.7) only READS the manifest, to grade
            # that the integrity check still bites after the decision-I/K
            # re-stamp; its every write goes to a TemporaryDirectory.
            self.assertTrue(
                hit.endswith(("test_scenario_schema.py", "test_profiles.py",
                              "test_generate.py",
                              "scenario_schema.py", "README.md", "SCHEMA.md",
                              "scenario-schema.json", "golden/expected.json")),
                "%s mentions the golden manifest. If it writes it, the "
                "manifest grades nothing; if it only reads it, add it to this "
                "list with a reason" % hit)
        self.assertIn("no_tool_writes_this_file", _manifest())
        self.assertIn("Nothing in this repository generates this manifest",
                      _manifest()["no_tool_writes_this_file"])

    def test_the_component_commits_no_scenario_outside_the_golden_directory(self):
        scenarios = os.path.join(HERE, "scenarios")
        self.assertFalse(
            os.path.isdir(scenarios),
            "this story commits no scenario file except the golden vectors; "
            "the corpus is a later story's output")


# ---------------------------------------------------------------------------
# The gate wiring this suite itself depends on
# ---------------------------------------------------------------------------

class GateWiring(unittest.TestCase):

    def test_check_profiles_runs_this_suite(self):
        makefile = read(os.path.join(BENCHMARK, "Makefile"))
        self.assertIn("python3 test_scenario_schema.py", makefile,
                      "check-profiles never runs this suite, so it is green "
                      "and unrun")

    def test_the_python3_guard_is_joined_to_the_run(self):
        makefile = read(os.path.join(BENCHMARK, "Makefile"))
        # Located by line start, not by splitting on the target name: the
        # guard's own echo contains `check-profiles:` and a naive split cuts
        # the recipe in half, which silently empties this check.
        recipe = []
        inside = False
        for line in makefile.splitlines():
            if line.startswith("check-profiles:"):
                inside = True
                continue
            if inside:
                if line.startswith(("\t", " ")):
                    recipe.append(line)
                    continue
                if not line.strip():
                    continue
                break
        self.assertTrue(recipe, "../Makefile has no check-profiles recipe")
        guard = [l for l in recipe if "python3 not found" in l]
        self.assertTrue(guard)
        self.assertTrue(guard[0].rstrip().endswith("; \\"),
                        "the guard is not joined to its run with `; \\`, so "
                        "`exit 0` ends only the guard's own shell and the "
                        "suites run anyway with error 127: %s" % guard[0])


if __name__ == "__main__":
    unittest.main(verbosity=2)
