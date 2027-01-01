#!/usr/bin/env python3
"""Story 10.4d: the rung declarations, graded with no cluster.

What these cases are for. The sweep is not run, so nothing here can check a
measured rung. What CAN be checked, and is, is that every declaration the
sweep would be graded by is enforced rather than described: that the axis is
a called function and not a restated one, that a rung target cannot be
published without MME's provisional reason, that a rung cannot be assigned by
the effect it turned out to deliver, that an overlapping pair refuses, and
that an absent interval estimator reads as UNDECIDABLE and never as a
separated rung.
"""
import contextlib
import io
import json
import os
import re
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import records
import regime
import estimator  # noqa: E402
import rungs
import validation_plan
import witness

HERE = os.path.dirname(os.path.abspath(__file__))

_RAISED = set()
_orig = rungs.Refusal.__init__


def _track(self, key, detail=""):
    _RAISED.add(key)
    _orig(self, key, detail)


rungs.Refusal.__init__ = _track


# Test isolation, verified rather than assumed -- the same mechanism
# test_witness.py uses, and for the same reason: a case that replaces
# `VALIDATED_INTERVAL_ESTIMATORS` and does not put it back leaves every later
# case able to reach ADMITTED, which is the one state this module exists to
# say is unreachable.
_PATCHABLE = (
    (rungs, "VALIDATED_INTERVAL_ESTIMATORS"),
    (rungs, "NOMINAL_MULTIPLES"),
    (witness, "mme"),
)
_PRISTINE = tuple((mod, name, getattr(mod, name)) for mod, name in _PATCHABLE)


@contextlib.contextmanager
def _patched(*targets):
    saved = [(mod, name, getattr(mod, name)) for mod, name, _ in targets]
    for mod, name, value in targets:
        setattr(mod, name, value)
    try:
        yield
    finally:
        for mod, name, value in saved:
            setattr(mod, name, value)


def tearDownModule():
    leaked = ["%s.%s" % (mod.__name__, name)
              for mod, name, was in _PRISTINE
              if getattr(mod, name) is not was]
    if leaked:
        raise AssertionError(
            "a case replaced these and did not restore them: "
            + ", ".join(leaked))
    missing = sorted(set(rungs.REFUSAL_KEYS) - _RAISED)
    if missing:
        raise AssertionError(
            "declared refusal keys that no case raises: " + ", ".join(missing))
    extra = sorted(_RAISED - set(rungs.REFUSAL_KEYS))
    if extra:
        raise AssertionError(
            "raised but undeclared, so no consumer can enumerate them: "
            + ", ".join(extra))


def _mme(value, provisional=True, reason="because"):
    return {"runtime": "synthetic", "MME": value, "F": value, "S": value,
            "binding_term": "S", "binding_reading": "between-run",
            "provisional": provisional, "provisional_reason": reason}


def ident(bounds, runtime="go", intervention_type="A"):
    """Fully identified evidence: every interval names its own runtime and
    its own intervention type.

    Since DW-143's second pass a bare `(lo, hi)` pair is NOT authoritative
    evidence -- `rungs.identified_evidence` refuses it -- so every case that
    wants to reach a LATER check has to hand over identified intervals. The
    cases that assert the identity refusals themselves deliberately do not
    use this helper.
    """
    return [{"runtime": runtime, "intervention_type": intervention_type,
             "interval": tuple(iv)} for iv in bounds]


class TheMagnitudeAxisIsAFunctionAndNotADeclaration(unittest.TestCase):
    """WITNESS.md recorded the axis as implemented at Story 10.4c while
    nothing divided the witness by the MME. These cases grade the arithmetic,
    not the claim."""

    def test_it_divides_the_shift_by_the_mme(self):
        a = witness.magnitude_in_mme_units(0.6, "synthetic", _mme(0.2))
        self.assertAlmostEqual(a["magnitude_mme_units"], 3.0)
        self.assertAlmostEqual(a["signed_mme_units"], 3.0)
        self.assertEqual(a["MME_ms"], 0.2)

    def test_the_axis_is_unsigned_and_the_direction_is_published_beside_it(self):
        """A fall of one MME and a rise of one MME are one magnitude -- P3's
        condition is |HL| >= MME. The sign must survive somewhere, or
        warm-up and saturation become the same observation."""
        up = witness.magnitude_in_mme_units(0.4, "synthetic", _mme(0.2))
        down = witness.magnitude_in_mme_units(-0.4, "synthetic", _mme(0.2))
        self.assertEqual(up["magnitude_mme_units"],
                         down["magnitude_mme_units"])
        self.assertEqual(up["signed_mme_units"], -down["signed_mme_units"])
        self.assertEqual((up["direction"], down["direction"]),
                         ("rise", "fall"))

    def test_an_mme_that_is_not_positive_is_refused_rather_than_dividing(self):
        for value in (0.0, -0.25, float("nan")):
            with self.assertRaises(witness.Refusal) as c:
                witness.magnitude_in_mme_units(0.4, "synthetic", _mme(value))
            self.assertEqual(c.exception.key,
                             "an_mme_is_not_a_positive_number", value)

    def test_rungs_calls_the_axis_rather_than_restating_it(self):
        """Proved by injecting a stand-in whose answer DIFFERS. A module that
        had its own copy of `abs(shift) / MME` would pass a round-trip test
        and fail this one."""
        sentinel = {"magnitude_mme_units": -99.0, "signed_mme_units": -99.0,
                    "MME_ms": 1.0, "direction": "none",
                    "reads_a_threshold": False, "provisional": True,
                    "provisional_reason": "r", "runtime": "x",
                    "shift_ms": 0.0}
        real = witness.magnitude_in_mme_units
        witness.magnitude_in_mme_units = lambda *a, **k: sentinel
        try:
            got = rungs.delivered_magnitude(0.4, "synthetic", _mme(0.2))
        finally:
            witness.magnitude_in_mme_units = real
        self.assertEqual(got["magnitude_mme_units"], -99.0,
                         "rungs computed a magnitude of its own instead of "
                         "calling the axis")

    def test_the_axis_reads_no_threshold(self):
        """test_witness.py's source-text ban, extended to this module."""
        with open(rungs.__file__) as fh:
            src = fh.read()
        for banned in ("thresholds/", "p95LatencyMs", "warmjudge",
                       "steadinessState"):
            self.assertNotIn(banned, src,
                             "the magnitude axis must not read a threshold "
                             "or a gate verdict: found %r" % banned)


class ARungTargetCarriesItsProvisionality(unittest.TestCase):

    def test_every_target_carries_mme_s_reason_verbatim(self):
        m = _mme(0.2, reason="the exact reason MME carries")
        for t in rungs.rung_targets("synthetic", m):
            self.assertTrue(t["provisional"])
            self.assertEqual(t["provisional_reason"],
                             "the exact reason MME carries")

    def test_a_target_whose_reason_was_dropped_fails(self):
        """The discriminating case. A rung published with `provisional: True`
        and no reason looks cautious and says nothing, which is what the
        reason exists to prevent."""
        m = _mme(0.2)
        m["provisional_reason"] = ""
        targets = rungs.rung_targets("synthetic", m)
        self.assertFalse(all(t["provisional_reason"] for t in targets),
                         "the fixture must drop the reason, or this case "
                         "proves nothing")
        self.assertFalse(
            all(t.get("provisional") and t.get("provisional_reason")
                for t in targets),
            "a rung target with no reason must not read as fully qualified")

    def test_the_real_runtimes_carry_the_real_reason(self):
        for rt in ("go", "python"):
            for t in rungs.rung_targets(rt):
                self.assertIn("NOT ESTABLISHED", t["provisional_reason"])
                self.assertEqual(t["provisional_reason"],
                                 witness.PROVISIONAL_REASON)

    def test_the_targets_are_one_three_and_nine_times_mme(self):
        ts = rungs.rung_targets("synthetic", _mme(0.25))
        self.assertEqual([t["nominal_multiple"] for t in ts], [1.0, 3.0, 9.0])
        self.assertEqual([t["target_ms"] for t in ts], [0.25, 0.75, 2.25])
        for t in ts:
            self.assertAlmostEqual(t["target_mme_units"],
                                   t["nominal_multiple"])

    def test_the_published_units_are_the_axis_read_back_not_the_multiple(self):
        """EXACT equality, at an MME where the two differ.

        `target_mme_units` goes through `magnitude_in_mme_units`, so at
        MME=0.1 the 3x rung reads back 3.0000000000000004: `3*0.1/0.1` is not
        exactly 3 in binary floating point. A field that copied
        `nominal_multiple` would give exactly 3.0 and pass the
        `assertAlmostEqual` above, which is why this one is `assertEqual`.
        The comment claiming a mismatch between axis and target "must
        surface here" was withdrawn rather than implemented: the only
        mismatch this code can produce is that rounding, and refusing on it
        would refuse a correct target.
        """
        ts = rungs.rung_targets("synthetic", _mme(0.1))
        self.assertEqual(ts[1]["target_mme_units"], 3.0000000000000004)
        self.assertNotEqual(ts[1]["target_mme_units"],
                            ts[1]["nominal_multiple"])

    def test_the_ladder_matches_the_arm_the_frozen_plan_sized(self):
        """A count agrees with any three numbers, so the count and the values
        are checked against each other."""
        self.assertEqual(len(rungs.NOMINAL_MULTIPLES),
                         validation_plan.LADDER_MAGNITUDES)


class ARungIsAssignedByItsNominalTarget(unittest.TestCase):

    def test_a_declared_multiple_maps_to_its_rung(self):
        self.assertEqual(rungs.assign_rung(1.0, "A"), 1)
        self.assertEqual(rungs.assign_rung(3.0, "A"), 2)
        self.assertEqual(rungs.assign_rung(9.0, "A"), 3)

    def test_a_measured_effect_is_refused_outright(self):
        """Re-binning by delivered effect converts a non-monotone response
        into a monotone one by moving the bins. Refusing the argument makes
        that unrepresentable rather than merely documented."""
        with self.assertRaises(rungs.Refusal) as c:
            rungs.assign_rung(intervention_type="A", measured_effect=2.384)
        self.assertEqual(c.exception.key,
                         "a_rung_may_not_be_assigned_by_its_measured_effect")

    def test_a_measured_effect_is_refused_even_beside_a_nominal_target(self):
        """The direction that matters: a caller passing BOTH must not have
        the nominal target quietly win, because then the refusal never fires
        on the call that actually re-bins."""
        with self.assertRaises(rungs.Refusal) as c:
            rungs.assign_rung(nominal_multiple=1.0, intervention_type="A",
                              measured_effect=9.0)
        self.assertEqual(c.exception.key,
                         "a_rung_may_not_be_assigned_by_its_measured_effect")

    def test_an_undeclared_multiple_is_refused(self):
        for bad in (2.0, 0.0, None, 27.0):
            with self.assertRaises(rungs.Refusal) as c:
                rungs.assign_rung(bad, "A")
            self.assertEqual(
                c.exception.key,
                "a_rung_target_is_not_a_declared_nominal_multiple", bad)


class RetriesAreBoundedAndNeverCoverAResult(unittest.TestCase):

    def test_a_failed_attempt_may_be_retried_within_the_limit(self):
        for v in rungs.RETRYABLE_VERDICTS:
            self.assertTrue(rungs.may_retry(v, 1), v)
            self.assertTrue(rungs.may_retry(v, rungs.MAX_RETRIES_PER_SLOT), v)

    def test_the_limit_bites_one_attempt_past_it(self):
        with self.assertRaises(rungs.Refusal) as c:
            rungs.may_retry("INADMISSIBLE", rungs.MAX_RETRIES_PER_SLOT + 1)
        self.assertEqual(c.exception.key,
                         "a_rung_slot_has_exhausted_its_retries")

    def test_a_scientific_result_may_never_be_retried(self):
        """MISSED DETECTION is what a detection floor is MADE of. Re-running
        it until it fires is fishing."""
        for v in rungs.USABLE_VERDICTS:
            with self.assertRaises(rungs.Refusal) as c:
                rungs.may_retry(v, 1)
            self.assertEqual(c.exception.key,
                             "a_usable_verdict_may_not_be_retried", v)

    def test_an_unknown_verdict_gets_its_own_key_not_the_usable_one(self):
        """The two conditions call for opposite responses -- accept the
        result, or fix the classifier -- and shared one key, so a caller
        matching on `exc.key` could not tell them apart. This asserts WHICH
        key each raises, not merely that both raise."""
        with self.assertRaises(rungs.Refusal) as unknown:
            rungs.may_retry("SOMETHING ELSE", 1)
        self.assertEqual(unknown.exception.key,
                         "a_verdict_is_in_neither_declared_vocabulary")
        with self.assertRaises(rungs.Refusal) as usable:
            rungs.may_retry(sorted(rungs.USABLE_VERDICTS)[0], 1)
        self.assertEqual(usable.exception.key,
                         "a_usable_verdict_may_not_be_retried")
        self.assertNotEqual(unknown.exception.key, usable.exception.key)

    def test_the_two_vocabularies_are_imported_not_restated(self):
        import classify_instability
        self.assertIs(rungs.RETRYABLE_VERDICTS,
                      classify_instability.RETRY_VERDICTS)
        self.assertIs(rungs.USABLE_VERDICTS,
                      classify_instability.USABLE_VERDICTS)

    def test_the_driver_does_not_yet_enforce_the_limit(self):
        """D3: proposed work is never recorded as completed. The ladder
        driver counts CONSECUTIVE failed attempts for its fail-fast and
        counts nothing per slot, so the limit is declared and not enforced --
        and the artifact says so. If a later story makes the driver honour
        it, this case fails and the artifact's claim must be corrected with
        it."""
        with open(os.path.join(HERE, "run-instability-ladder.sh")) as fh:
            src = fh.read()
        self.assertNotIn("MAX_RETRIES", src)
        self.assertIn("DECLARED_NOT_ENFORCED",
                      json.dumps(rungs.committed()["retries"]))


class TheSegmentLengthBranchStillBites(unittest.TestCase):
    """White-box, and necessary.

    No runtime validates, so the real registry refuses on the ESTIMATOR
    before any length is examined and the segment-length refusal becomes
    unreachable from outside. The branch still has to work for the day the
    corpus is large enough, so it is exercised against an injected registry
    rather than left to rot behind an earlier refusal."""

    def setUp(self):
        self.saved = (rungs.VALIDATED_INTERVAL_ESTIMATORS,
                      rungs.VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME,
                      rungs.VALIDATED_SEGMENT_LENGTHS)
        rungs.VALIDATED_INTERVAL_ESTIMATORS = (rungs.ESTIMATOR_NAME,)
        rungs.VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME = {
            "go": (60, 100, 140), "python": ()}
        # The INTERSECTION, as the real derivation computes it: `python`
        # validates nothing, so an unnamed runtime must resolve to empty.
        # Setting this to go's lengths would quietly let an unnamed runtime
        # inherit them, which is the hole the per-runtime registry closed.
        rungs.VALIDATED_SEGMENT_LENGTHS = ()

    def tearDown(self):
        (rungs.VALIDATED_INTERVAL_ESTIMATORS,
         rungs.VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME,
         rungs.VALIDATED_SEGMENT_LENGTHS) = self.saved

    def _state(self, **over):
        args = dict(estimator=rungs.ESTIMATOR_NAME, during_samples=140,
                    runtime="go", intervention_type="A")
        args.update(over)
        # Identified to the runtime ACTUALLY being graded, so the evidence
        # never disagrees with the call and the segment-length branch is
        # what answers.
        intervals = ident([(1.0, 1.2), (2.9, 3.1), (8.8, 9.2)],
                          runtime=args["runtime"] or "go",
                          intervention_type=args["intervention_type"])
        return rungs.separation_state(intervals, **args)

    def test_a_validated_length_is_admitted(self):
        self.assertEqual(self._state()["state"], "ADMITTED")

    def test_an_unvalidated_length_is_refused(self):
        got = self._state(during_samples=15)
        self.assertEqual(got["state"], "INVALID")
        self.assertEqual(
            got["refusal_key"],
            "an_interval_is_from_an_unvalidated_segment_length")

    def test_a_runtime_that_validates_nothing_is_refused(self):
        """`python` cannot inherit `go`'s validation through a shared
        estimator name."""
        got = self._state(runtime="python")
        self.assertEqual(
            got["refusal_key"],
            "an_interval_is_from_an_unvalidated_segment_length")

    def test_an_unnamed_runtime_is_refused(self):
        """Refused OUTRIGHT since DW-143's second pass, rather than via an
        empty length intersection. A rung target is a multiple of the
        runtime's own MME, so an unnamed runtime is a verdict in no units --
        a stronger answer to the same question, and one that does not rest
        on the intersection happening to come out empty."""
        got = self._state(runtime=None)
        self.assertEqual(got["refusal_key"], "a_rung_verdict_needs_a_runtime")
        self.assertEqual(got["state"], "INVALID")


class SeparationIsUndecidableWithNoEstimator(unittest.TestCase):

    BOUNDS = [(1.0, 1.2), (2.9, 3.1), (8.8, 9.2)]
    THREE = property(lambda self: ident(self.BOUNDS))

    def test_no_estimator_is_undecidable_and_blocks_acceptance(self):
        v = rungs.rung_separation(self.THREE, runtime="go",
                                  intervention_type="A")
        self.assertEqual(v["state"], "UNDECIDABLE")
        self.assertTrue(v["acceptance_blocked"])
        self.assertEqual(rungs.acceptance(v)["acceptance"], "BLOCKED")

    def test_an_absent_estimator_is_never_admitted(self):
        """The case the acceptance criterion names: asserting ADMITTED on an
        absent estimator must fail. Disjoint intervals are supplied on
        purpose -- the rungs may well be separated, and that is exactly when
        a default-to-ADMITTED implementation would look right."""
        v = rungs.rung_separation(self.THREE, runtime="go",
                                  intervention_type="A")
        self.assertNotEqual(v["state"], "ADMITTED")
        pairs = rungs.adjacent_overlaps(self.THREE, "A", "go")
        self.assertTrue(all(p["separates"] for p in pairs),
                        "the fixture must be separable, or this case does "
                        "not discriminate")

    def test_the_validated_lengths_are_derived_per_runtime(self):
        """Not typed here and not typed in `rungs.py`: read from
        `estimator.json`, the artifact that measured them. PER RUNTIME,
        because the answer differs by runtime -- a global list would be a
        claim about `python` the campaign does not support."""
        want = {rt: tuple(ns) for rt, ns
                in estimator.committed()["validated_by_runtime"].items()}
        self.assertEqual(rungs.VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME, want)
        self.assertEqual(
            rungs.VALIDATED_SEGMENT_LENGTHS,
            tuple(estimator.committed()["validated_for_both_runtimes"]))
        self.assertEqual(
            rungs.VALIDATED_INTERVAL_ESTIMATORS,
            (rungs.ESTIMATOR_NAME,) if any(want.values()) else ())

    def test_no_runtime_validates_and_the_model_is_still_per_runtime(self):
        """Once this asserted that `go` validated and `python` did not.
        Enforcing derivation/evaluation independence in the estimator's
        campaign left NEITHER validating -- 19 graded runs give 9 disjoint
        pairs against a floor of 10 -- so what must be asserted now is that
        the per-runtime machinery survives an all-empty answer. A shared
        empty result is not the same thing as no per-runtime result."""
        by_rt = rungs.VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME
        self.assertTrue(by_rt, "the per-runtime registry vanished entirely")
        for runtime, lengths in by_rt.items():
            self.assertEqual(
                tuple(lengths), (),
                "%s validates a length again; if the corpus grew, restore "
                "the discriminating tests this replaced" % runtime)
        self.assertEqual(tuple(rungs.VALIDATED_SEGMENT_LENGTHS), ())
        self.assertEqual(tuple(rungs.VALIDATED_INTERVAL_ESTIMATORS), ())

    def test_an_unnamed_runtime_cannot_be_answered_affirmatively(self):
        """Asking whether an interval is admissible without saying whose
        interval it is must not come back yes."""
        self.assertEqual(rungs.validated_segment_lengths(None),
                         rungs.VALIDATED_SEGMENT_LENGTHS)
        self.assertEqual(rungs.VALIDATED_SEGMENT_LENGTHS, ())

    def test_an_unmeasured_runtime_is_refused(self):
        with self.assertRaises(rungs.Refusal) as c:
            rungs.validated_segment_lengths("rust")
        self.assertEqual(c.exception.key,
                         "an_unvalidated_interval_estimator_may_not_be_used")

    def test_an_interval_from_an_unvalidated_segment_length_is_refused(self):
        """The condition that stops a validated NAME from readmitting the
        historical segment. Proved on the real registry, with intervals that
        would otherwise be ADMITTED, so a missing check shows up as a pass
        rather than as a different refusal."""
        self.assertNotIn(witness.DURING_SAMPLES,
                         rungs.VALIDATED_SEGMENT_LENGTHS)
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(self.THREE, rungs.ESTIMATOR_NAME,
                                  witness.DURING_SAMPLES,
                                  runtime="go",
                                  intervention_type="A")
        # On the REAL registry nothing is validated, so the estimator
        # objection fires first -- the stronger one. The segment-length
        # branch itself is exercised against an injected registry in
        # TheSegmentLengthBranchStillBites, because behind an earlier
        # refusal it would otherwise never run.
        self.assertEqual(c.exception.key,
                         "an_unvalidated_interval_estimator_may_not_be_used")

    def test_an_omitted_segment_length_is_refused_rather_than_defaulted(self):
        """`during_samples=None` must not pass. A default would make the
        condition advisory."""
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(self.THREE, rungs.ESTIMATOR_NAME,
                                  runtime="go",
                                  intervention_type="A")
        self.assertEqual(c.exception.key,
                         "an_unvalidated_interval_estimator_may_not_be_used")

    def test_admitted_is_unreachable_while_no_runtime_validates(self):
        """The honest inverse of what this test used to assert.

        It used to find a validated runtime and prove ADMITTED reachable.
        No runtime validates now, so the reachable-state claim is withdrawn
        and the refusal is asserted instead -- for every runtime, at every
        length on the ladder, so nothing slips through on a default."""
        for runtime in rungs.VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME:
            intervals = ident([(1.0, 1.2), (2.9, 3.1), (8.8, 9.2)],
                              runtime=runtime)
            for during in (15, 30, 60, 100, 140):
                got = rungs.separation_state(
                    intervals, estimator=rungs.ESTIMATOR_NAME,
                    during_samples=during, runtime=runtime,
                    intervention_type="A")
                self.assertEqual(
                    got["state"], "INVALID",
                    "%s at %d reached %s with no validated length"
                    % (runtime, during, got["state"]))
                # With NO estimator validated the estimator check fires
                # first, which is the right precedence: an unvalidated
                # procedure is a stronger objection than an unvalidated
                # length of a valid one.
                self.assertEqual(
                    got["refusal_key"],
                    "an_unvalidated_interval_estimator_may_not_be_used")

    def test_an_unnamed_runtime_cannot_be_answered_affirmatively(self):
        """The direction the derivation cannot see: an omitted runtime must
        resolve to the empty intersection, never to yes."""
        self.assertEqual(tuple(rungs.validated_segment_lengths()), ())
        with self.assertRaises(rungs.Refusal):
            rungs.validated_segment_lengths("no-such-runtime")

    def test_the_four_criteria_travel_into_the_artifact(self):
        """A reader must be able to find out that a validated length means
        four measured things and not one, and that the width criterion is
        the one that fails first."""
        sep = rungs.committed()["separation"]
        text = sep["separation_rests_on_four_measured_criteria"]
        self.assertIn("NARROWER THAN THE RUNG GAP", text)
        self.assertIn("CALIBRATED", text)
        with open(rungs.DOCUMENT) as fh:
            doc = fh.read()
        self.assertIn("NARROWER THAN THE RUNG GAP", doc)

    def test_the_per_runtime_breakdown_is_published(self):
        """Computing it is not publishing it: the runtime that does NOT
        validate has to be visible in the rendered document."""
        sep = rungs.committed()["separation"]
        by_rt = sep["validated_segment_lengths_by_runtime"]
        self.assertEqual(
            by_rt, {k: list(v) for k, v
                    in rungs.VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME.items()})
        with open(rungs.DOCUMENT) as fh:
            doc = fh.read()
        for rt in by_rt:
            self.assertIn("`%s`" % rt, doc)

    def test_an_unvalidated_estimator_is_refused_before_any_interval_is_read(self):
        """Ordered before the arithmetic: a reader who sees a separation
        verdict must not be able to infer the estimator behind it was
        acceptable. Proved with intervals that would REFUSE on overlap -- if
        the overlap test ran first the key would be the overlap one."""
        overlapping = ident([(1.0, 5.0), (2.0, 6.0), (3.0, 7.0)])
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(overlapping, estimator="moving-block-2W",
                                  runtime="go",
                                  intervention_type="A")
        self.assertEqual(
            c.exception.key,
            "an_unvalidated_interval_estimator_may_not_be_used")

    def test_a_partial_ladder_is_refused(self):
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(ident([(1.0, 1.2), (2.9, 3.1)]),
                                  runtime="go",
                                  intervention_type="A")
        self.assertEqual(
            c.exception.key,
            "a_separation_verdict_needs_one_interval_per_rung")

    def test_an_unordered_interval_is_refused(self):
        with self.assertRaises(rungs.Refusal) as c:
            rungs.adjacent_overlaps(
                ident([(1.2, 1.0), (2.9, 3.1), (8.8, 9.2)]), "A", "go")
        self.assertEqual(c.exception.key, "an_interval_is_not_ordered")

    def test_an_unordered_interval_outranks_the_no_estimator_verdict(self):
        """ON THE ONLY REACHABLE PATH. The order check ran inside
        `adjacent_overlaps`, which `estimator=None` returns before reaching,
        so `rung_separation([(5.0, 1.0), ...])` answered UNDECIDABLE while
        REFUSAL_STATES maps its key to INVALID and the artifact publishes
        INVALID > REFUSED > UNDECIDABLE > ADMITTED. With no validated
        estimator in the repository, `estimator=None` is the only path a
        caller can take, so the precedence held on no reachable path at all.
        """
        bad = ident([(5.0, 1.0), (2.9, 3.1), (8.8, 9.2)])
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(bad, runtime="go",
                                  intervention_type="A")
        self.assertEqual(c.exception.key, "an_interval_is_not_ordered")
        state = rungs.separation_state(bad, runtime="go",
                                       intervention_type="A")
        self.assertEqual(state["state"], "INVALID")
        self.assertTrue(state["acceptance_blocked"])
        # The discriminating half: the SAME call with ordered intervals and
        # the same absent estimator is UNDECIDABLE, so this is the order
        # check biting and not a blanket refusal.
        self.assertEqual(
            rungs.separation_state(
                ident([(0.9, 1.1), (2.9, 3.1), (8.8, 9.2)]),
                                   runtime="go",
                                   intervention_type="A")
            ["state"], "UNDECIDABLE")

    def test_an_undeclared_state_is_refused_by_its_own_key(self):
        """`acceptance` raised `a_separation_verdict_needs_one_interval_per_
        rung` -- a key about the SHAPE of the question -- with a detail about
        the precedence order, on a branch no case exercised."""
        with self.assertRaises(rungs.Refusal) as c:
            rungs.acceptance({"state": "WOBBLE"})
        self.assertEqual(
            c.exception.key,
            "a_separation_state_is_not_in_the_declared_precedence")
        for state in rungs.STATE_PRECEDENCE:
            self.assertEqual(
                rungs.acceptance({"state": state})["acceptance"],
                "NOT BLOCKED" if state == "ADMITTED" else "BLOCKED", state)

    def test_the_state_vocabulary_is_the_house_one(self):
        """Declared here and held to `profiles/criteria.py`'s own tuple,
        which is read out of that file rather than recalled."""
        path = os.path.join(os.path.dirname(HERE), "profiles", "criteria.py")
        with open(path) as fh:
            src = fh.read()
        m = re.search(r"STATE_PRECEDENCE\s*=\s*\((.*?)\)", src, re.S)
        self.assertIsNotNone(m, "criteria.py declares no STATE_PRECEDENCE")
        declared = tuple(re.findall(r'"([A-Z]+)"', m.group(1)))
        self.assertEqual(rungs.STATE_PRECEDENCE, declared)


class AnOverlappingLadderIsRefusedAsUngraded(unittest.TestCase):
    """Graded against SYNTHETIC intervals with a stand-in estimator registry,
    because no real estimator exists. The registry is patched rather than the
    overlap test, so the arithmetic under test is the shipped one."""

    STANDIN = ("synthetic-validated",)

    def test_disjoint_rungs_under_a_validated_estimator_are_admitted(self):
        with _patched((rungs, "VALIDATED_INTERVAL_ESTIMATORS", self.STANDIN),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS", (60,)),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME",
                       {"go": (60,), "python": (60,)})):
            v = rungs.rung_separation(
                ident([(1.0, 1.2), (2.9, 3.1), (8.8, 9.2)]),
                                      estimator="synthetic-validated",
                                      during_samples=60,
                                      runtime="go",
                                      intervention_type="A")
        self.assertEqual(v["state"], "ADMITTED")
        self.assertFalse(v["acceptance_blocked"])
        self.assertEqual(rungs.acceptance(v)["acceptance"], "NOT BLOCKED")

    def test_a_touching_pair_is_an_overlap(self):
        """The boundary. `regime.separates` admits only a strict gap, so two
        intervals sharing an endpoint overlap -- which is the conservative
        side for a ladder whose rungs must be told apart."""
        with _patched((rungs, "VALIDATED_INTERVAL_ESTIMATORS", self.STANDIN),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS", (60,)),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME",
                       {"go": (60,), "python": (60,)})):
            with self.assertRaises(rungs.Refusal) as c:
                rungs.rung_separation(
                    ident([(1.0, 3.0), (3.0, 5.0), (8.8, 9.2)]),
                                      estimator="synthetic-validated",
                                      during_samples=60,
                                      runtime="go",
                                      intervention_type="A")
        self.assertEqual(c.exception.key,
                         "adjacent_rungs_deliver_overlapping_effects")
        self.assertIn("1/2", c.exception.detail)

    def test_a_contained_pair_is_an_overlap_too(self):
        """The distinction a set-disjointness test got wrong: one range
        strictly inside another shares no endpoint and is not separated."""
        pairs = rungs.adjacent_overlaps(
            ident([(1.0, 9.0), (3.0, 4.0), (20.0, 21.0)]), "A", "go")
        self.assertFalse(pairs[0]["separates"])
        self.assertEqual(pairs[0]["why"], "contained")
        self.assertTrue(pairs[1]["separates"])

    def test_the_refusal_names_which_pair_overlapped(self):
        with _patched((rungs, "VALIDATED_INTERVAL_ESTIMATORS", self.STANDIN),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS", (60,)),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME",
                       {"go": (60,), "python": (60,)})):
            with self.assertRaises(rungs.Refusal) as c:
                rungs.rung_separation(
                    ident([(1.0, 1.2), (2.9, 3.1), (3.0, 9.2)]),
                                      estimator="synthetic-validated",
                                      during_samples=60,
                                      runtime="go",
                                      intervention_type="A")
        self.assertIn("2/3", c.exception.detail)
        self.assertNotIn("1/2", c.exception.detail)

    def test_the_overlap_test_is_regime_separates_rather_than_a_second_copy(self):
        """Proved by injecting a stand-in whose verdict differs: a module
        with its own comparison passes on the real data and fails here."""
        real = regime.separates
        regime.separates = lambda groups, field: {
            "field": field, "separates": False, "why": "stand-in"}
        try:
            pairs = rungs.adjacent_overlaps(
                ident([(1.0, 1.2), (2.9, 3.1), (8.8, 9.2)]), "A", "go")
        finally:
            regime.separates = real
        self.assertTrue(all(p["why"] == "stand-in" for p in pairs),
                        "rungs did not call regime.separates")

    def test_the_state_surface_maps_the_refusals_onto_the_precedence(self):
        with _patched((rungs, "VALIDATED_INTERVAL_ESTIMATORS", self.STANDIN),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS", (60,)),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME",
                       {"go": (60,), "python": (60,)})):
            refused = rungs.separation_state(
                ident([(1.0, 3.0), (3.0, 5.0), (8.8, 9.2)]),
                estimator="synthetic-validated", during_samples=60,
                runtime="go",
                intervention_type="A")
        self.assertEqual(refused["state"], "REFUSED")
        self.assertTrue(refused["acceptance_blocked"])
        invalid = rungs.separation_state(ident([(1.0, 1.2)]), runtime="go",
                                         intervention_type="A")
        self.assertEqual(invalid["state"], "INVALID")
        self.assertTrue(invalid["acceptance_blocked"])
        self.assertEqual(
            [s for s in rungs.STATE_PRECEDENCE
             if s in (refused["state"], invalid["state"])],
            ["INVALID", "REFUSED"],
            "a definitive refusal must outrank nothing less definitive")


class TheArtifactReportsWhatDidNotShip(unittest.TestCase):
    """Computing a value is not publishing it. These read the committed
    artifact and the rendered document, not the functions."""

    def setUp(self):
        self.reg = rungs.committed()
        with open(rungs.DOCUMENT) as fh:
            self.flat = " ".join(fh.read().split())

    def test_ac_4_is_reported_unmet_with_its_named_prerequisite(self):
        ac = self.reg["ac_4"]
        self.assertEqual(ac["status"], "UNMET")
        self.assertIn("AC-4: UNMET", self.flat)
        joined = " ".join(ac["prerequisites_of_the_sweep"])
        self.assertIn("O1", joined)
        self.assertIn("coverage", joined)
        self.assertIn("ledger entry 142", joined)
        self.assertIn("AC-4 is unmet, so Story 10.4d stays open", self.flat)
        self.assertIn("says nothing about a sweep that was never run",
                      self.flat)

    def test_no_figure_claims_a_separated_rung(self):
        text = json.dumps(self.reg)
        self.assertEqual(self.reg["separation"]["today"]["state"],
                         "UNDECIDABLE")
        self.assertEqual(self.reg["separation"]["today"]["acceptance"],
                         "BLOCKED")
        # The registry is EMPTY AGAIN. O1.1's resolution was withdrawn when
        # derivation/evaluation independence was enforced in the estimator's
        # campaign: 19 graded runs leave 9 disjoint pairs against a floor of
        # 10, so no rate can be bounded and no runtime validates. The claim
        # under test is unchanged -- no separated rung is asserted -- but it
        # now holds for the original reason rather than the later one.
        self.assertEqual(
            self.reg["separation"]["validated_interval_estimators"], [])
        self.assertEqual(self.reg["separation"]["today"]["state"],
                         "UNDECIDABLE")
        self.assertIn("no calibration sweep has been run",
                      self.reg["separation"]["today"]
                      ["why_it_is_still_undecidable"])
        self.assertIn("no rung is separated", text)
        self.assertIn("no detection floor has a value", text)

    def test_the_published_targets_recompute_from_the_tool(self):
        for rt in ("go", "python"):
            ts = rungs.rung_targets(rt)
            self.assertEqual(
                [t["target_ms"] for t in ts],
                [t["target_ms"] for t in self.reg["rungs"][rt]["targets"]])
            for t in ts:
                self.assertIn("%.6f" % t["target_ms"], self.flat,
                              "RUNGS.md does not carry %s's %gx target"
                              % (rt, t["nominal_multiple"]))

    def test_a_runtime_with_no_axis_records_its_refusal_key(self):
        """Not a target of zero and not an omitted row: java and node have no
        MME, and a ladder cannot be declared on an axis that does not
        exist."""
        for rt in ("java", "node"):
            block = self.reg["rungs"][rt]
            self.assertIsNone(block["targets"])
            self.assertEqual(block["refused"],
                             "a_regime_carries_fewer_than_two_runs")
            self.assertIn(block["refused"], self.flat)

    def test_the_fourth_class_is_recorded_with_its_corpus(self):
        rc = self.reg["run_class"]
        self.assertEqual(rc["class"], "calibration-run")
        self.assertEqual(rc["corpus"], records.CORPUS_CALIBRATION)
        self.assertIn(rc["class"], records.RUN_CLASSES)
        self.assertIn("no calibration run exists", json.dumps(self.reg).lower())

    def test_every_refusal_key_is_in_the_rendered_document(self):
        """The enforcement surface the story is ABOUT.
        `adjacent_rungs_deliver_overlapping_effects` appeared twice in
        rungs.json and zero times in RUNGS.md, as did `an_interval_is_not_
        ordered`, `refusal_states` and `overlap_refusal_key`: a reader of the
        document could not see that the ladder is refused when rungs overlap,
        which is the whole of what I4 asks for."""
        published = [r["key"] for r in self.reg["refusals"]]
        self.assertEqual(published, list(rungs.REFUSAL_KEYS))
        for r in self.reg["refusals"]:
            self.assertIn("`%s`" % r["key"], self.flat,
                          "RUNGS.md does not name %s" % r["key"])
            self.assertIn(r["refuses"], self.flat)

    def test_the_document_states_which_state_each_refusal_produces(self):
        """The state column, read out of the document, with the mapping
        asserted in BOTH directions: a key in REFUSAL_STATES renders its
        state and a key outside it renders none, so a table that printed
        `INVALID` for everything fails."""
        self.assertEqual(self.reg["separation"]["refusal_states"],
                         dict(rungs.REFUSAL_STATES))
        self.assertIn("`adjacent_rungs_deliver_overlapping_effects` | "
                      "`REFUSED`", self.flat)
        self.assertIn("`an_interval_is_not_ordered` | `INVALID`", self.flat)
        self.assertIn("`a_usable_verdict_may_not_be_retried` | —", self.flat)
        for r in self.reg["refusals"]:
            self.assertEqual(r["about_separation"],
                             r["key"] in rungs.REFUSAL_STATES, r["key"])
        self.assertIn("`%s`" % self.reg["separation"]["overlap_refusal_key"],
                      self.flat)
        self.assertIn(self.reg["assignment"]
                      ["an_undeclared_multiple_is_refused"].rstrip("."),
                      self.flat)
        self.assertIn(self.reg["run_class"]["declared_in"], self.flat)

    def test_the_rung_table_is_generated_from_the_targets(self):
        """The header and the row were hardcoded as `rung 1 (1x) | rung 2
        (3x) | rung 3 (9x)` with `ts[0]/ts[1]/ts[2]` one line below a
        sentence generated from the multiples, so changing NOMINAL_MULTIPLES
        to any other three values still satisfied the LADDER_MAGNITUDES
        count guard and rendered a document that misstated every rung. This
        re-renders under a changed ladder and asserts the header MOVED."""
        for t in self.reg["rungs"]["go"]["targets"]:
            self.assertIn("rung %d (%gx)" % (t["rung"], t["nominal_multiple"]),
                          self.flat)
        with _patched((rungs, "NOMINAL_MULTIPLES", (1.0, 2.0, 4.0))):
            moved = " ".join(rungs.render(rungs.registered_rungs()).split())
        self.assertIn("rung 2 (2x)", moved)
        self.assertIn("rung 3 (4x)", moved)
        self.assertNotIn("rung 2 (3x)", moved)
        self.assertNotIn("rung 3 (9x)", moved)

    def test_each_refused_runtime_carries_its_own_explanation(self):
        """`declared_rungs` wrote one stock sentence about "no second
        admissible clean run" whatever `exc.key` was, and `render` printed
        the FIRST refused runtime's detail for every refused runtime -- so a
        second runtime refused for a different reason would have been
        published under the first one's explanation."""
        for rt in ("java", "node"):
            block = self.reg["rungs"][rt]
            self.assertEqual(block["detail"], rt,
                             "the detail must be the refusal's own, which "
                             "for this upstream key is the runtime name")
            self.assertIn("No rung target is declarable for `%s`. Refused: "
                          "`%s` (detail: `%s`)."
                          % (rt, block["refused"], block["detail"]),
                          self.flat)

    def test_the_provenance_sentences_are_this_artifact_s_own(self):
        """`records.register`'s defaults describe the reference load and the
        selection rule -- neither registered here -- and its `fixed_before`
        claims everything predates a measurement, which this artifact's own
        `regenerate_when` contradicts: the targets are multiples of a
        MEASURED MME. The block is outside `content_sha256`, so correcting it
        moved no hash."""
        block = self.reg["registration"]
        self.assertNotEqual(block["why_one_hash"], records.WHY_ONE_HASH)
        self.assertNotEqual(block["fixed_before"], records.FIXED_BEFORE)
        self.assertNotIn("reference load", block["why_one_hash"])
        self.assertNotIn("selection rule", block["why_one_hash"])
        self.assertIn("magnitude axis", block["why_one_hash"])
        self.assertIn("multiples of an MME measured", block["fixed_before"])
        self.assertNotIn("content_sha256", block["hashed_over"].split(" ")[0])

    def test_the_sweep_is_sized_for_the_runtimes_that_have_an_axis(self):
        """`calibration_sweep` carried `runtimes_with_an_axis = 2` next to a
        warning that "a count agrees with any three numbers at all", and
        nothing tied it to the runtimes rungs.json declares targets for.
        `validation_plan` cannot import `rungs` -- that is a cycle -- so the
        cross-check lives here, and it checks the NAMES, not just the
        count."""
        sweep = validation_plan.committed()["campaign_size"]["calibration_sweep"]
        with_axis = sorted(rt for rt in self.reg["rungs"]
                           if self.reg["rungs"][rt]["targets"] is not None)
        self.assertEqual(sorted(sweep["runtimes_with_a_magnitude_axis"]),
                         with_axis)
        self.assertEqual(sweep["runtimes_with_a_magnitude_axis_count"],
                         len(with_axis))
        self.assertEqual(
            sweep["runs"],
            sweep["rungs_per_runtime_per_type"]
            * validation_plan.INTERVENTION_TYPES * len(with_axis))

    def test_the_two_clean_run_populations_are_distinguished(self):
        """`all 58 clean runs` here and `60 clean-arm runs` in
        validation-plan.json count two different populations of one corpus,
        and sat in the same artifact pair saying so nowhere."""
        joined = json.dumps(self.reg)
        self.assertIn("58 counts the", joined)
        self.assertIn("29 go + 29 python", joined)
        plan = json.dumps(validation_plan.committed())
        self.assertIn("which_population_the_counts_are_over", plan)
        self.assertIn("29 go + 29 python + 1 node + 1 java", plan)

    def test_the_document_is_what_the_tool_renders(self):
        with open(rungs.DOCUMENT) as fh:
            self.assertEqual(fh.read(), rungs.render(self.reg))

    def test_the_committed_hash_recomputes(self):
        self.assertEqual(records.content_hash(self.reg),
                         self.reg["registration"]["content_sha256"])

    def test_the_bare_gate_refuses_a_stale_artifact(self):
        out = io.StringIO()
        err = io.StringIO()
        reg = dict(self.reg)
        reg["story"] = "tampered"
        real = rungs.committed
        rungs.committed = lambda: reg
        try:
            with contextlib.redirect_stdout(out), \
                    contextlib.redirect_stderr(err):
                rc = rungs.main([])
        finally:
            rungs.committed = real
        self.assertEqual(rc, 1)
        self.assertIn("regenerate it", err.getvalue())


class EvidenceIsKeyedByInterventionType(unittest.TestCase):
    """Ledger entry DW-143: AC-4 asks for separation evidence "per runtime
    AND per intervention type", and this module keyed on runtime alone.

    These cases grade the dimension itself -- that an intervention identity
    is REQUIRED, that an undeclared one is refused, and that evidence cannot
    cross types. The pooling cases matter most: before DW-143 a caller could
    hand rung 1's interval from intervention A and rung 2's from B and get a
    separation verdict attributed to A alone.
    """

    THREE = [(1.0, 1.2), (2.9, 3.1), (8.8, 9.2)]
    STANDIN = ("synthetic-validated",)

    def _tagged(self, *types):
        """Intervals tagged with their own intervention type, one per rung."""
        return [{"runtime": "go", "intervention_type": t, "interval": iv}
                for t, iv in zip(types, self.THREE)]

    # --- the identity is required ------------------------------------------

    def test_rung_separation_refuses_a_missing_intervention_type(self):
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(self.THREE)
        self.assertEqual(c.exception.key,
                         "a_rung_verdict_needs_an_intervention_type")

    def test_adjacent_overlaps_refuses_a_missing_intervention_type(self):
        with self.assertRaises(rungs.Refusal) as c:
            rungs.adjacent_overlaps(self.THREE)
        self.assertEqual(c.exception.key,
                         "a_rung_verdict_needs_an_intervention_type")

    def test_assign_rung_refuses_a_missing_intervention_type(self):
        with self.assertRaises(rungs.Refusal) as c:
            rungs.assign_rung(3.0)
        self.assertEqual(c.exception.key,
                         "a_rung_verdict_needs_an_intervention_type")

    def test_an_undeclared_intervention_type_is_refused(self):
        for bad in ("Z", "a", "", 0, "AB"):
            with self.assertRaises(rungs.Refusal) as c:
                rungs.rung_separation(self.THREE, runtime="go",
                                                  intervention_type=bad)
            self.assertEqual(c.exception.key,
                             "an_intervention_type_is_not_declared")

    def test_missing_and_undeclared_are_different_refusals(self):
        """They have different remedies: one caller forgot to say which
        actuator, the other named one this campaign does not grade. Reporting
        both under one key would hide which mistake was made."""
        with self.assertRaises(rungs.Refusal) as missing:
            rungs.assign_rung(3.0, None)
        with self.assertRaises(rungs.Refusal) as undeclared:
            rungs.assign_rung(3.0, "Z")
        self.assertNotEqual(missing.exception.key, undeclared.exception.key)

    def test_the_identity_is_checked_before_the_interval_count(self):
        """Ordering, asserted by the case that discriminates it: a caller
        with the WRONG NUMBER of intervals and no named intervention must
        hear about the intervention. If the count ran first, a typeless
        verdict could still be produced for a correctly-sized ladder."""
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation([(1.0, 1.2)])
        self.assertEqual(c.exception.key,
                         "a_rung_verdict_needs_an_intervention_type")

    def test_the_identity_is_checked_before_the_estimator(self):
        """The other ordering that matters. On the real registry the
        estimator refusal is the one that normally fires, so a type check
        placed after it would never be reached in practice."""
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(self.THREE,
                                  estimator=rungs.ESTIMATOR_NAME,
                                  during_samples=140, runtime="go")
        self.assertEqual(c.exception.key,
                         "a_rung_verdict_needs_an_intervention_type")

    def test_assign_rung_refuses_a_measured_effect_before_the_type(self):
        """The post hoc re-binning is the worse mistake and keeps its key
        even when the intervention is also missing."""
        with self.assertRaises(rungs.Refusal) as c:
            rungs.assign_rung(measured_effect=2.384)
        self.assertEqual(c.exception.key,
                         "a_rung_may_not_be_assigned_by_its_measured_effect")

    # --- evidence cannot cross types ---------------------------------------

    def test_pooled_evidence_is_refused(self):
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(self._tagged("A", "B", "A"),
                                  runtime="go",
                                  intervention_type="A")
        self.assertEqual(
            c.exception.key,
            "rung_evidence_may_not_be_pooled_across_intervention_types")
        self.assertIn("rung 2", c.exception.detail)

    def test_the_refusal_names_every_foreign_rung_not_only_the_first(self):
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(self._tagged("A", "B", "B"),
                                  runtime="go",
                                  intervention_type="A")
        self.assertIn("rung 2", c.exception.detail)
        self.assertIn("rung 3", c.exception.detail)

    def test_pooling_is_refused_in_both_directions(self):
        """Not just 'B leaking into A'. A verdict for B handed A's intervals
        is the same defect, and a guard that compared against a hardcoded
        first type would pass one direction and fail the other."""
        for grading, foreign in (("A", "B"), ("B", "A")):
            with self.assertRaises(rungs.Refusal) as c:
                rungs.rung_separation(self._tagged(grading, foreign, grading),
                                      runtime="go",
                                      intervention_type=grading)
            self.assertEqual(
                c.exception.key,
                "rung_evidence_may_not_be_pooled_across_intervention_types")

    def test_uniformly_tagged_evidence_for_the_named_type_is_accepted(self):
        """The direction that proves the guard is not simply refusing every
        tagged interval: all three tagged with the type being graded must get
        through to the ordinary verdict."""
        v = rungs.rung_separation(self._tagged("A", "A", "A"),
                                  runtime="go",
                                  intervention_type="A")
        self.assertEqual(v["state"], "UNDECIDABLE")
        self.assertEqual(v["intervention_type"], "A")

    def test_an_untagged_interval_is_refused_not_adopted(self):
        """INVERTED by DW-143's second pass. This case used to assert that a
        bare pair is "taken as the named type, because the caller has just
        named it" -- which is precisely the hole Codex's review reproduced:
        under an injected validated estimator an untagged ladder reached
        ADMITTED, attributed to whichever type the caller happened to pass.
        A bare pair carries no claim of its own, and that is now the reason
        it is REFUSED rather than the reason it is adopted."""
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(self.THREE, runtime="go",
                                  intervention_type="B")
        self.assertEqual(c.exception.key,
                         "an_evidence_interval_carries_no_intervention_type")

    def test_an_interval_tagged_with_an_undeclared_type_is_refused(self):
        with self.assertRaises(rungs.Refusal) as c:
            rungs.rung_separation(self._tagged("A", "Z", "A"),
                                  runtime="go",
                                  intervention_type="A")
        self.assertEqual(c.exception.key,
                         "an_intervention_type_is_not_declared")

    def test_adjacent_overlaps_refuses_pooled_evidence_too(self):
        """The arithmetic surface, not only the verdict wrapper: a caller
        reaching past `rung_separation` must not get a pooled overlap table."""
        with self.assertRaises(rungs.Refusal) as c:
            rungs.adjacent_overlaps(self._tagged("A", "B", "A"), "A", "go")
        self.assertEqual(
            c.exception.key,
            "rung_evidence_may_not_be_pooled_across_intervention_types")

    def test_separation_state_maps_the_pooling_refusal_onto_the_precedence(self):
        got = rungs.separation_state(self._tagged("A", "B", "A"),
                                     runtime="go",
                                     intervention_type="A")
        self.assertEqual(
            got["refusal_key"],
            "rung_evidence_may_not_be_pooled_across_intervention_types")
        self.assertIn(got["state"], rungs.STATE_PRECEDENCE)
        self.assertTrue(got["acceptance_blocked"])
        self.assertEqual(rungs.acceptance(got)["acceptance"], "BLOCKED")

    # --- with an INJECTED validated estimator -------------------------------

    def test_pooled_evidence_is_refused_even_under_a_validated_estimator(self):
        """The case that matters most, and the one the real registry cannot
        reach: with a validated estimator injected, a pooled ladder whose
        rungs ARE disjoint would otherwise be ADMITTED. The pooling refusal
        must fire before the arithmetic that would admit it."""
        with _patched((rungs, "VALIDATED_INTERVAL_ESTIMATORS", self.STANDIN),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS", (60,)),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME",
                       {"go": (60,), "python": (60,)})):
            with self.assertRaises(rungs.Refusal) as c:
                rungs.rung_separation(self._tagged("A", "B", "A"),
                                      estimator="synthetic-validated",
                                      during_samples=60,
                                      runtime="go",
                                      intervention_type="A")
        self.assertEqual(
            c.exception.key,
            "rung_evidence_may_not_be_pooled_across_intervention_types")

    def test_the_same_ladder_uniformly_tagged_is_admitted(self):
        """The control for the case above. Same intervals, same estimator,
        same length -- only the foreign tag replaced by the graded one. It is
        ADMITTED, which proves the refusal above came from the POOLING and
        not from the injection being wrong.

        Renamed by DW-143's second pass: the control used to be described as
        the ladder "untagged", but an untagged ladder is now refused, and
        uniformly tagged is what it actually passes."""
        with _patched((rungs, "VALIDATED_INTERVAL_ESTIMATORS", self.STANDIN),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS", (60,)),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME",
                       {"go": (60,), "python": (60,)})):
            v = rungs.rung_separation(self._tagged("A", "A", "A"),
                                      estimator="synthetic-validated",
                                      during_samples=60,
                                      runtime="go",
                                      intervention_type="A")
        self.assertEqual(v["state"], "ADMITTED")
        self.assertEqual(v["intervention_type"], "A")

    def test_an_admitted_verdict_claims_only_its_own_intervention(self):
        """An ADMITTED verdict must say which intervention it is about, or a
        reader takes it for the ladder as a whole."""
        with _patched((rungs, "VALIDATED_INTERVAL_ESTIMATORS", self.STANDIN),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS", (60,)),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME",
                       {"go": (60,), "python": (60,)})):
            v = rungs.rung_separation(self._tagged("B", "B", "B"),
                                      estimator="synthetic-validated",
                                      during_samples=60,
                                      runtime="go",
                                      intervention_type="B")
        self.assertEqual(v["intervention_type"], "B")
        self.assertIn("B", v["why"])
        self.assertTrue(all(p["intervention_type"] == "B" for p in v["pairs"]),
                        "every pair must carry the type it was graded under")

    def test_a_verdict_for_one_type_is_not_inherited_by_the_other(self):
        """Admitting A must leave B undecided. A registry-level pass that
        admitted both would be the pooling defect one level up."""
        with _patched((rungs, "VALIDATED_INTERVAL_ESTIMATORS", self.STANDIN),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS", (60,)),
                      (rungs, "VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME",
                       {"go": (60,), "python": (60,)})):
            admitted = rungs.rung_separation(
                self._tagged("A", "A", "A"), estimator="synthetic-validated",
                during_samples=60, runtime="go",
                                   intervention_type="A")
            overlapping_for_b = rungs.separation_state(
                [{"runtime": "go", "intervention_type": "B",
                  "interval": iv}
                 for iv in [(1.0, 3.0), (3.0, 5.0), (8.8, 9.2)]],
                estimator="synthetic-validated", during_samples=60,
                runtime="go",
                intervention_type="B")
        self.assertEqual(admitted["state"], "ADMITTED")
        self.assertEqual(overlapping_for_b["state"], "REFUSED")
        self.assertEqual(overlapping_for_b["intervention_type"], "B")


class TheInterventionVocabularyIsDerived(unittest.TestCase):
    """Derived from the validation plan's own arm, not restated here."""

    def test_the_ids_are_the_plans_own(self):
        declared = tuple(i["id"] for i
                         in validation_plan.instability_arm()["interventions"])
        self.assertEqual(rungs.INTERVENTION_TYPES, declared)

    def test_there_are_as_many_as_the_plan_sizes_the_sweep_for(self):
        """The guard that runs at import, asserted here too: the sweep is
        sized `LADDER_MAGNITUDES * INTERVENTION_TYPES`, so a type added to
        the arm without resizing would mis-size the sweep silently."""
        self.assertEqual(len(rungs.INTERVENTION_TYPES),
                         validation_plan.INTERVENTION_TYPES)

    def test_the_sweep_is_sized_per_intervention_type(self):
        sweep = validation_plan.calibration_sweep()
        self.assertEqual(
            sweep["runs_per_runtime"],
            sweep["rungs_per_runtime_per_type"]
            * len(rungs.INTERVENTION_TYPES))

    def test_every_declared_type_has_a_published_description(self):
        for t in rungs.INTERVENTION_TYPES:
            self.assertIn(t, rungs.INTERVENTION_WHAT)
            self.assertTrue(rungs.INTERVENTION_WHAT[t].strip())


class TheArtifactCarriesThePerTypeDimension(unittest.TestCase):
    """Read out of the COMMITTED artifact and the RENDERED document, not from
    a function only this suite calls -- this repository's third recorded
    pitfall is that computing a value is not publishing it."""

    @classmethod
    def setUpClass(cls):
        cls.reg = rungs.committed()
        with open(rungs.DOCUMENT, encoding="utf-8") as fh:
            cls.doc = fh.read()

    def test_every_runtime_with_an_axis_carries_every_type(self):
        seen = False
        for runtime, block in self.reg["rungs"].items():
            if block["targets"] is None:
                self.assertNotIn("per_intervention_type", block)
                continue
            seen = True
            per = block["per_intervention_type"]
            self.assertEqual(sorted(per), sorted(rungs.INTERVENTION_TYPES))
        self.assertTrue(seen, "no runtime declares targets at all")

    def test_every_per_type_cell_is_empty_and_says_why(self):
        """The dimension ships; the evidence does not. A cell carrying a
        setting or an interval would be a measurement nothing took."""
        for block in self.reg["rungs"].values():
            for row in (block.get("per_intervention_type") or {}).values():
                self.assertIsNone(row["calibrated_setting"])
                self.assertIsNone(row["delivered_effect_intervals"])
                self.assertEqual(row["separation_state"], "UNDECIDABLE")
                self.assertTrue(
                    row["separation_is_undecidable_because"].strip())

    def test_the_document_renders_the_per_type_table(self):
        self.assertIn("Per intervention type", self.doc)
        for t in rungs.INTERVENTION_TYPES:
            self.assertRegex(
                self.doc, r"\|\s*(go|python|java|node)\s*\|\s*%s\s*\|" % t)

    def test_the_pooling_refusal_is_published_in_the_document(self):
        self.assertIn(
            "rung_evidence_may_not_be_pooled_across_intervention_types",
            self.doc)

    def test_the_artifact_states_the_per_type_half_of_ac_4(self):
        ac = self.reg["ac_4"]
        self.assertEqual(ac["status"], "UNMET")
        self.assertIn("per_type", " ".join(ac))
        self.assertIn("does NOT make AC-4 met",
                      ac["the_per_type_half_of_the_wording"])

    def test_the_withdrawn_pr_63_conclusion_is_gone(self):
        """Commit 620a935 withdrew PR #63's 'ADMITTED is reachable'. The
        artifact must not still carry it, and must name the withdrawal."""
        today = self.reg["separation"]["today"]
        self.assertNotIn("admitted_is_reachable_but_unreached", today)
        self.assertIn("admitted_is_unreachable", today)
        self.assertIn("620a935", today["admitted_is_unreachable"])
        self.assertIn("620a935", self.doc)

    def test_the_registry_is_still_empty_on_disk(self):
        """Nothing in this change may grant a validated estimator."""
        self.assertEqual(tuple(rungs.VALIDATED_INTERVAL_ESTIMATORS), ())
        self.assertEqual(
            self.reg["separation"]["validated_interval_estimators"], [])


class EvidenceMustBeFullyIdentified(unittest.TestCase):
    """Codex's independent review of e56f4fc, reproduced and fixed here.

    DW-143's first implementation keyed the VERDICT by intervention type but
    let the EVIDENCE go unidentified: a bare `(lo, hi)` pair, a `None` tag or
    an absent tag were all taken as "the type the caller just named", and the
    runtime was never checked against the evidence at all. Under an injected
    validated estimator every one of these reached `ADMITTED`:

      bare untagged pairs            -> ADMITTED
      explicit None tag              -> ADMITTED
      tag key absent                 -> ADMITTED
      python-tagged, grading go      -> ADMITTED   (and no runtime in the verdict)
      malformed mapping              -> KeyError: 'lower'   (unhandled)
      non-numeric bounds ("a","b")   -> a GRADED overlap refusal from garbage
      inf bound                      -> a GRADED overlap refusal

    Authoritative evidence now has to say what produced it, and every one of
    the above is a declared refusal.
    """

    STANDIN = ("synthetic-validated",)
    BOUNDS = ((1.0, 1.2), (2.9, 3.1), (8.8, 9.2))

    def setUp(self):
        self._p = _patched(
            (rungs, "VALIDATED_INTERVAL_ESTIMATORS", self.STANDIN),
            (rungs, "VALIDATED_SEGMENT_LENGTHS", (60,)),
            (rungs, "VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME",
             {"go": (60,), "python": (60,)}))
        self._p.__enter__()
        self.addCleanup(self._p.__exit__, None, None, None)

    def ev(self, runtime="go", intervention_type="A", bounds=None):
        """Fully identified evidence: every interval names both identities."""
        return [{"runtime": runtime, "intervention_type": intervention_type,
                 "interval": iv}
                for iv in (bounds if bounds is not None else self.BOUNDS)]

    def grade(self, intervals, **over):
        args = dict(estimator="synthetic-validated", during_samples=60,
                    runtime="go", intervention_type="A")
        args.update(over)
        return rungs.rung_separation(intervals, **args)

    # --- positive controls, kept deliberately ------------------------------

    def test_fully_identified_evidence_is_admitted(self):
        """The control for every refusal below. Same bounds, same estimator,
        same length -- identified, and therefore graded."""
        v = self.grade(self.ev())
        self.assertEqual(v["state"], "ADMITTED")
        self.assertEqual(v["runtime"], "go")
        self.assertEqual(v["intervention_type"], "A")

    def test_an_admitted_verdict_preserves_both_identities(self):
        v = self.grade(self.ev(runtime="python", intervention_type="B"),
                       runtime="python", intervention_type="B")
        self.assertEqual(v["state"], "ADMITTED")
        self.assertEqual(v["runtime"], "python")
        self.assertEqual(v["intervention_type"], "B")
        self.assertTrue(all(p["runtime"] == "python"
                            and p["intervention_type"] == "B"
                            for p in v["pairs"]),
                        "every pair must carry both identities")

    def test_identified_evidence_still_refuses_a_real_overlap(self):
        """Identification must not become a way past the overlap test."""
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(self.ev(bounds=((1.0, 3.0), (3.0, 5.0), (8.8, 9.2))))
        self.assertEqual(c.exception.key,
                         "adjacent_rungs_deliver_overlapping_effects")

    # --- D1: a bare pair is not authoritative evidence ----------------------

    def test_a_bare_numeric_pair_is_not_authoritative_evidence(self):
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(list(self.BOUNDS))
        self.assertEqual(c.exception.key,
                         "an_evidence_interval_carries_no_intervention_type")

    def test_an_explicit_none_intervention_tag_is_refused(self):
        with self.assertRaises(rungs.Refusal) as c:
            self.grade([{"runtime": "go", "intervention_type": None,
                         "interval": iv} for iv in self.BOUNDS])
        self.assertEqual(c.exception.key,
                         "an_evidence_interval_carries_no_intervention_type")

    def test_an_absent_intervention_tag_is_refused(self):
        with self.assertRaises(rungs.Refusal) as c:
            self.grade([{"runtime": "go", "interval": iv}
                        for iv in self.BOUNDS])
        self.assertEqual(c.exception.key,
                         "an_evidence_interval_carries_no_intervention_type")

    def test_the_refusal_names_the_rung_that_is_unidentified(self):
        bad = self.ev()
        bad[1] = {"runtime": "go", "interval": self.BOUNDS[1]}
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(bad)
        self.assertIn("rung 2", c.exception.detail)

    # --- D2: runtime identity -----------------------------------------------

    def test_python_tagged_evidence_is_refused_when_grading_go(self):
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(self.ev(runtime="python"), runtime="go")
        self.assertEqual(c.exception.key,
                         "rung_evidence_may_not_be_pooled_across_runtimes")

    def test_runtime_pooling_is_refused_in_both_directions(self):
        for grading, foreign in (("go", "python"), ("python", "go")):
            bad = self.ev(runtime=grading)
            bad[1] = dict(bad[1], runtime=foreign)
            with self.assertRaises(rungs.Refusal) as c:
                self.grade(bad, runtime=grading)
            self.assertEqual(
                c.exception.key,
                "rung_evidence_may_not_be_pooled_across_runtimes")

    def test_an_absent_runtime_tag_is_refused(self):
        with self.assertRaises(rungs.Refusal) as c:
            self.grade([{"intervention_type": "A", "interval": iv}
                        for iv in self.BOUNDS])
        self.assertEqual(c.exception.key,
                         "an_evidence_interval_carries_no_runtime")

    def test_an_undeclared_runtime_tag_is_refused(self):
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(self.ev(runtime="rust"), runtime="rust")
        self.assertEqual(c.exception.key, "a_runtime_is_not_declared")

    def test_a_verdict_needs_a_runtime(self):
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(self.ev(), runtime=None)
        self.assertEqual(c.exception.key, "a_rung_verdict_needs_a_runtime")

    def test_runtime_and_intervention_pooling_are_different_refusals(self):
        """Different remedies, so different keys: one mixed runtimes, the
        other mixed actuators."""
        rt = self.ev()
        rt[1] = dict(rt[1], runtime="python")
        iv = self.ev()
        iv[1] = dict(iv[1], intervention_type="B")
        with self.assertRaises(rungs.Refusal) as a:
            self.grade(rt)
        with self.assertRaises(rungs.Refusal) as b:
            self.grade(iv)
        self.assertNotEqual(a.exception.key, b.exception.key)

    # --- D3: malformed bounds ------------------------------------------------

    def test_a_mapping_with_no_bounds_is_a_declared_refusal(self):
        """It raised an unhandled `KeyError: 'lower'`."""
        bad = self.ev()
        bad[0] = {"runtime": "go", "intervention_type": "A"}
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(bad)
        self.assertEqual(c.exception.key, "an_evidence_interval_is_malformed")

    def test_no_malformed_shape_raises_anything_but_a_refusal(self):
        """The general form: whatever the shape, the answer is a declared
        refusal and never a `KeyError`, `TypeError` or `ValueError`."""
        shapes = [
            {}, {"interval": None}, {"interval": ()}, {"interval": (1.0,)},
            {"interval": (1.0, 2.0, 3.0)}, {"lower": 1.0},
            {"upper": 2.0}, {"interval": "1,2"}, {"interval": {"a": 1}},
        ]
        for shape in shapes:
            bad = self.ev()
            bad[0] = dict({"runtime": "go", "intervention_type": "A"}, **shape)
            with self.assertRaises(rungs.Refusal) as c:
                self.grade(bad)
            self.assertIn(c.exception.key, rungs.REFUSAL_KEYS,
                          "shape %r raised an undeclared key" % (shape,))

    def test_non_numeric_bounds_are_refused_not_graded(self):
        """The worst of the three: `("a", "b")` ordered fine under string
        comparison and came back as a GRADED overlap refusal -- a verdict
        computed from garbage, which is worse than a crash."""
        bad = self.ev()
        bad[0] = {"runtime": "go", "intervention_type": "A",
                  "interval": ("a", "b")}
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(bad)
        self.assertEqual(c.exception.key, "an_evidence_interval_is_malformed")

    def test_non_finite_bounds_are_refused(self):
        for bound in ((float("nan"), 1.2), (1.0, float("inf")),
                      (float("-inf"), 1.2), (float("inf"), float("inf"))):
            bad = self.ev()
            bad[0] = {"runtime": "go", "intervention_type": "A",
                      "interval": bound}
            with self.assertRaises(rungs.Refusal) as c:
                self.grade(bad)
            self.assertEqual(c.exception.key,
                             "an_evidence_interval_is_malformed",
                             "bound %r was not refused as malformed" % (bound,))

    def test_a_boolean_is_not_a_number_here(self):
        """`True` is an `int` in Python. A bound of `True` is a typing
        accident, not a magnitude of 1.0."""
        bad = self.ev()
        bad[0] = {"runtime": "go", "intervention_type": "A",
                  "interval": (True, 1.2)}
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(bad)
        self.assertEqual(c.exception.key, "an_evidence_interval_is_malformed")

    def test_the_lower_upper_spelling_is_accepted(self):
        """Both spellings are supported, so the refusal above is about
        MISSING bounds and not about which key names them."""
        v = self.grade([{"runtime": "go", "intervention_type": "A",
                         "lower": lo, "upper": hi}
                        for lo, hi in self.BOUNDS])
        self.assertEqual(v["state"], "ADMITTED")

    def test_malformed_is_checked_before_the_ordering(self):
        """A malformed bound must not be reported as an unordered one: nan
        came back `an_interval_is_not_ordered`, which says the bounds are the
        wrong way round when in fact one of them is not a number."""
        bad = self.ev()
        bad[0] = {"runtime": "go", "intervention_type": "A",
                  "interval": (float("nan"), 1.2)}
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(bad)
        self.assertNotEqual(c.exception.key, "an_interval_is_not_ordered")

    # --- the no-evidence path still works -----------------------------------

    def test_no_evidence_at_all_is_undecidable_not_invalid(self):
        """`None` means no sweep has produced an interval, which is the state
        on disk. It is UNDECIDABLE, and it is NOT a malformed question."""
        v = rungs.rung_separation(None, runtime="go", intervention_type="A")
        self.assertEqual(v["state"], "UNDECIDABLE")
        self.assertTrue(v["acceptance_blocked"])
        self.assertEqual(v["runtime"], "go")
        self.assertEqual(v["intervention_type"], "A")

    def test_an_empty_list_is_a_partial_ladder_not_no_evidence(self):
        """The distinction `None` exists to make: zero intervals is a ladder
        with missing rungs, which is INVALID."""
        got = rungs.separation_state([], runtime="go", intervention_type="A")
        self.assertEqual(got["state"], "INVALID")


class EvidenceMustBeWellFormedAndRepresentable(unittest.TestCase):
    """Codex's second independent review, of d312aad, reproduced and fixed.

    The identity half held. Three shapes still got past the well-formedness
    half, and each reached a different kind of wrong answer:

      interval and lower/upper disagreeing -> ADMITTED on one of the two
      a bound of 10**400                   -> OverflowError   (unhandled)
      evidence that is a scalar (True, 1)  -> TypeError        (unhandled)

    The first is the one that matters most: an interval stating its bounds
    twice, differently, was graded on whichever spelling `_bounds_of` looked
    at first, so a ladder whose `lower`/`upper` pair overlaps its neighbour
    was ADMITTED on the strength of its `interval` pair. The other two are
    the same defect class as the malformed-mapping `KeyError` the first
    review found: a declared refusal exists for evidence that is not
    evidence, and these did not reach it.
    """

    STANDIN = ("synthetic-validated",)
    BOUNDS = ((1.0, 1.2), (2.9, 3.1), (8.8, 9.2))

    def setUp(self):
        self._p = _patched(
            (rungs, "VALIDATED_INTERVAL_ESTIMATORS", self.STANDIN),
            (rungs, "VALIDATED_SEGMENT_LENGTHS", (60,)),
            (rungs, "VALIDATED_SEGMENT_LENGTHS_BY_RUNTIME",
             {"go": (60,), "python": (60,)}))
        self._p.__enter__()
        self.addCleanup(self._p.__exit__, None, None, None)

    def ev(self, bounds=None, **extra):
        return [dict({"runtime": "go", "intervention_type": "A",
                      "interval": iv}, **extra)
                for iv in (bounds if bounds is not None else self.BOUNDS)]

    def grade(self, intervals, **over):
        args = dict(estimator="synthetic-validated", during_samples=60,
                    runtime="go", intervention_type="A")
        args.update(over)
        return rungs.rung_separation(intervals, **args)

    # --- positive controls ---------------------------------------------------

    def test_identified_well_formed_evidence_is_still_admitted(self):
        """The control. Nothing below may be bought by refusing valid
        evidence."""
        self.assertEqual(self.grade(self.ev())["state"], "ADMITTED")

    def test_both_spellings_agreeing_are_accepted(self):
        """Redundant is not contradictory. When the two spellings say the
        same thing it does not matter which one is read, which is exactly
        why agreement is safe and disagreement is not."""
        same = [{"runtime": "go", "intervention_type": "A", "interval": iv,
                 "lower": iv[0], "upper": iv[1]} for iv in self.BOUNDS]
        self.assertEqual(self.grade(same)["state"], "ADMITTED")

    def test_ordinary_integer_bounds_are_still_numbers(self):
        """The representability refusal is about the float range, not about
        integers: a bound of `1` is a magnitude of 1.0."""
        self.assertEqual(
            self.grade(self.ev(bounds=((1, 2), (4, 5), (8, 9))))["state"],
            "ADMITTED")

    def test_a_very_large_but_representable_bound_is_accepted(self):
        """1e+300 is finite and representable. The boundary is the float
        range, and a value inside it is graded like any other."""
        v = self.grade(self.ev(bounds=((1.0, 1.2), (2.9, 3.1),
                                       (1e+300, 1e+301))))
        self.assertEqual(v["state"], "ADMITTED")

    # --- D5: an interval that states its bounds twice, differently ----------

    def test_contradictory_spellings_are_refused(self):
        bad = [{"runtime": "go", "intervention_type": "A", "interval": iv,
                "lower": 500.0, "upper": 600.0} for iv in self.BOUNDS]
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(bad)
        self.assertEqual(c.exception.key,
                         "an_evidence_interval_contradicts_itself")

    def test_a_contradiction_is_refused_rather_than_resolved_either_way(self):
        """The discriminating case. The `interval` spelling separates and
        the `lower`/`upper` spelling overlaps its neighbour, so a tool
        reading the first ADMITS and a tool reading the second reports an
        overlap. Both are a choice between two stated bounds, and the
        answer is that the evidence does not state one pair of bounds."""
        bad = [{"runtime": "go", "intervention_type": "A",
                "interval": (1.0, 1.2), "lower": 1.0, "upper": 9.0},
               {"runtime": "go", "intervention_type": "A",
                "interval": (2.9, 3.1), "lower": 2.9, "upper": 3.1},
               {"runtime": "go", "intervention_type": "A",
                "interval": (8.8, 9.2), "lower": 8.8, "upper": 9.2}]
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(bad)
        self.assertEqual(c.exception.key,
                         "an_evidence_interval_contradicts_itself")
        self.assertNotEqual(c.exception.key,
                            "adjacent_rungs_deliver_overlapping_effects")

    def test_the_contradiction_refusal_names_the_rung_and_both_pairs(self):
        bad = self.ev()
        bad[1] = dict(bad[1], lower=77.0, upper=78.0)
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(bad)
        self.assertIn("rung 2", c.exception.detail)
        self.assertIn("77.0", c.exception.detail)

    def test_half_a_second_spelling_is_malformed_not_contradictory(self):
        """`interval` plus a bare `lower` states the bounds once and a half.
        That is a construction error in the record, not two claims that
        disagree, so it is malformed rather than contradictory."""
        for half in ({"lower": 1.0}, {"upper": 9.0}):
            bad = self.ev()
            bad[0] = dict(bad[0], **half)
            with self.assertRaises(rungs.Refusal) as c:
                self.grade(bad)
            self.assertEqual(c.exception.key,
                             "an_evidence_interval_is_malformed",
                             "half-spelling %r" % (half,))

    def test_a_contradiction_is_refused_on_the_arithmetic_surface_too(self):
        """`adjacent_overlaps` validates identified evidence itself, so the
        hole has to close there as well as in `rung_separation`."""
        bad = [{"runtime": "go", "intervention_type": "A",
                "interval": (1.0, 1.2), "lower": 5.0, "upper": 6.0},
               {"runtime": "go", "intervention_type": "A",
                "interval": (2.9, 3.1)}]
        with self.assertRaises(rungs.Refusal) as c:
            rungs.adjacent_overlaps(bad, "A", "go")
        self.assertEqual(c.exception.key,
                         "an_evidence_interval_contradicts_itself")

    # --- D6: a bound outside the float range --------------------------------

    def test_an_unrepresentable_integer_bound_is_a_declared_refusal(self):
        """It raised `OverflowError: int too large to convert to float`."""
        bad = self.ev()
        bad[0] = {"runtime": "go", "intervention_type": "A",
                  "interval": (1, 10 ** 400)}
        with self.assertRaises(rungs.Refusal) as c:
            self.grade(bad)
        self.assertEqual(c.exception.key,
                         "an_evidence_interval_bound_is_not_representable")

    def test_unrepresentable_bounds_are_refused_in_both_spellings(self):
        for iv in ({"interval": (-(10 ** 400), 1)},
                   {"lower": -(10 ** 400), "upper": 1},
                   {"lower": 1, "upper": 10 ** 400},
                   {"interval": (10 ** 400, 10 ** 401)}):
            bad = self.ev()
            bad[0] = dict({"runtime": "go", "intervention_type": "A"}, **iv)
            with self.assertRaises(rungs.Refusal) as c:
                self.grade(bad)
            self.assertEqual(
                c.exception.key,
                "an_evidence_interval_bound_is_not_representable",
                "shape %r was not refused as unrepresentable" % (iv,))

    def test_unrepresentable_is_distinct_from_non_finite(self):
        """`inf` is a float that says "unbounded"; `10**400` is an exact
        integer the float range cannot hold. Different mistakes in the
        producing tool, so different keys."""
        big = self.ev()
        big[0] = {"runtime": "go", "intervention_type": "A",
                  "interval": (1, 10 ** 400)}
        inf = self.ev()
        inf[0] = {"runtime": "go", "intervention_type": "A",
                  "interval": (1.0, float("inf"))}
        with self.assertRaises(rungs.Refusal) as a:
            self.grade(big)
        with self.assertRaises(rungs.Refusal) as b:
            self.grade(inf)
        self.assertNotEqual(a.exception.key, b.exception.key)

    # --- D7: evidence that is not a sequence of intervals -------------------

    def test_a_scalar_is_not_a_ladder(self):
        """`True` and `1` raised `TypeError: object is not iterable` from
        inside the dict-detection walk."""
        for scalar in (True, False, 1, 0, 1.5, -2):
            with self.assertRaises(rungs.Refusal) as c:
                self.grade(scalar)
            self.assertEqual(
                c.exception.key,
                "rung_evidence_is_not_a_sequence_of_intervals",
                "scalar %r was not refused" % (scalar,))

    def test_a_scalar_is_refused_on_the_arithmetic_surface_too(self):
        for scalar in (True, 1, 2.5):
            with self.assertRaises(rungs.Refusal) as c:
                rungs.adjacent_overlaps(scalar, "A", "go")
            self.assertEqual(
                c.exception.key,
                "rung_evidence_is_not_a_sequence_of_intervals")

    def test_one_interval_mapping_passed_alone_is_refused(self):
        """A single mapping iterates as its KEY STRINGS, which reached the
        identity refusal by accident and named rung 1 as the string
        `intervention_type`. One interval is not a ladder."""
        with self.assertRaises(rungs.Refusal) as c:
            self.grade({"runtime": "go", "intervention_type": "A",
                        "interval": (1.0, 1.2)})
        self.assertEqual(c.exception.key,
                         "rung_evidence_is_not_a_sequence_of_intervals")

    def test_a_string_is_not_a_sequence_of_intervals(self):
        """A string IS iterable, so it did not crash -- it walked character
        by character and refused rung 1 for carrying no intervention type,
        which describes the character `a` and not the mistake."""
        with self.assertRaises(rungs.Refusal) as c:
            self.grade("ab")
        self.assertEqual(c.exception.key,
                         "rung_evidence_is_not_a_sequence_of_intervals")

    def test_a_scalar_is_not_read_as_no_evidence(self):
        """The distinction `None` exists to make, in the third direction:
        `None` is UNDECIDABLE, `[]` is a partial ladder, and a scalar is
        not evidence at all. None of the three may be read as another."""
        got = rungs.separation_state(1, runtime="go", intervention_type="A")
        self.assertEqual(got["state"], "INVALID")
        self.assertEqual(
            rungs.rung_separation(None, runtime="go",
                                  intervention_type="A")["state"],
            "UNDECIDABLE")

    def test_a_tuple_of_intervals_is_accepted(self):
        """The guard refuses non-sequences, not non-lists."""
        self.assertEqual(self.grade(tuple(self.ev()))["state"], "ADMITTED")

    def test_a_generator_of_intervals_is_accepted(self):
        """Materialised rather than refused: an iterator is a sequence of
        intervals that has not been spelled out yet, and refusing it would
        be a type rule rather than an evidence rule."""
        self.assertEqual(self.grade(iter(self.ev()))["state"], "ADMITTED")

    # --- every new key is declared, and nothing is graded from garbage ------

    def test_the_three_new_keys_are_declared_and_invalid(self):
        for key in ("an_evidence_interval_contradicts_itself",
                    "an_evidence_interval_bound_is_not_representable",
                    "rung_evidence_is_not_a_sequence_of_intervals"):
            self.assertIn(key, rungs.REFUSAL_KEYS)
            self.assertEqual(rungs.REFUSAL_STATES.get(key), "INVALID",
                             "%s must be INVALID: it says the evidence was "
                             "not evidence" % key)
            self.assertIn(key, rungs.REFUSAL_GLOSSES)

    def test_no_shape_in_this_class_escapes_as_a_python_exception(self):
        """The general form of all three defects: whatever the shape, the
        answer is a declared `Refusal` and never an `OverflowError`, a
        `TypeError` or a graded verdict computed from it."""
        shapes = [
            True, 1, 0.5, "ab", b"ab", object(),
            {"runtime": "go", "intervention_type": "A"},
            [{"runtime": "go", "intervention_type": "A",
              "interval": (1, 10 ** 400)}],
            [{"runtime": "go", "intervention_type": "A",
              "interval": (1.0, 1.2), "lower": 9.0, "upper": 9.1}],
        ]
        for shape in shapes:
            try:
                self.grade(shape)
            except rungs.Refusal as exc:
                self.assertIn(exc.key, rungs.REFUSAL_KEYS,
                              "shape %r raised an undeclared key" % (shape,))
            except Exception as exc:  # noqa: BLE001 -- that is the defect
                self.fail("shape %r raised %s: %s"
                          % (shape, type(exc).__name__, exc))
            else:
                self.fail("shape %r was graded rather than refused" % (shape,))


class NoStaleNameSurvivesTheRewrite(unittest.TestCase):
    """`check_not_pooled` was deleted in d312aad and replaced by
    `identified_evidence`, but the module's own docstrings, the registered
    artifact and the rendered document all still told a reader to look for
    it. A named enforcement surface that does not exist is worse than no
    name at all: a reader greps for it, finds nothing, and cannot tell
    whether the check was removed or merely renamed."""

    GONE = ("check_not_pooled",)

    @classmethod
    def setUpClass(cls):
        with open(os.path.join(rungs.HERE, "rungs.py"), encoding="utf-8") as fh:
            cls.source = fh.read()
        with open(rungs.DOCUMENT, encoding="utf-8") as fh:
            cls.doc = fh.read()
        cls.reg = rungs.committed()

    def test_the_function_really_is_gone(self):
        self.assertFalse(hasattr(rungs, "check_not_pooled"))

    def test_no_stale_name_survives_in_the_source(self):
        for name in self.GONE:
            self.assertNotIn(name, self.source,
                             "%s is still named in rungs.py" % name)

    def test_no_stale_name_survives_in_the_artifact_or_the_document(self):
        for blob, where in ((json.dumps(self.reg), "rungs.json"),
                            (self.doc, "RUNGS.md")):
            for name in self.GONE:
                self.assertNotIn(name, blob,
                                 "%s is still named in %s" % (name, where))

    def test_the_replacement_is_named_where_the_stale_name_was(self):
        """Not merely deleted: the document must still say WHICH surface
        refuses pooled evidence, or the rewrite removes the claim instead
        of correcting it."""
        self.assertIn("identified_evidence", self.doc)


class NoClaimSurvivesTheWithdrawnValidation(unittest.TestCase):
    """Commit 620a935 withdrew O1.1's result. Every claim that O1.1 resolved
    must be gone from the module, the artifact and the document -- the first
    DW-143 pass corrected one field and left `what_resolved_the_estimator_half`
    asserting the opposite, which RUNGS.md then published."""

    @classmethod
    def setUpClass(cls):
        cls.reg = rungs.committed()
        with open(rungs.DOCUMENT, encoding="utf-8") as fh:
            cls.doc = fh.read()

    def test_the_artifact_does_not_claim_o1_1_resolved(self):
        sep = self.reg["separation"]
        self.assertNotIn("what_resolved_the_estimator_half", sep)

    def test_no_published_sentence_says_o1_1_is_resolved(self):
        for blob, where in ((json.dumps(self.reg), "rungs.json"),
                            (self.doc, "RUNGS.md")):
            # The strong form: the withdrawn wording appears NOWHERE, not
            # even quoted inside its own correction notice. A correction that
            # reproduces the claim it withdraws still puts the sentence in
            # the document, where a search or a later copy-paste finds it.
            for claim in ("O1.1, by measurement", "O1.1 is resolved",
                          "ADMITTED is reachable"):
                self.assertNotIn(
                    claim, blob,
                    "%s still claims O1.1 resolved: %r" % (where, claim))

    def test_the_document_states_the_withdrawal(self):
        self.assertIn("620a935", self.doc)
        self.assertRegex(self.doc, r"(?i)withdr")

    def test_no_sentence_claims_validation_at_an_empty_list_of_lengths(self):
        """The self-contradiction the stale field published: 'covers at least
        nominally at during-segment lengths []'. A claim of validation at no
        lengths at all is not a weaker claim, it is an incoherent one."""
        self.assertNotIn("during-segment lengths [] ", self.doc)
        self.assertNotIn("lengths [] for both runtimes", self.doc)

    def test_the_estimator_half_is_reported_unresolved(self):
        sep = self.reg["separation"]
        self.assertIn("what_the_estimator_half_still_needs", sep)
        self.assertRegex(sep["what_the_estimator_half_still_needs"],
                         r"(?i)not resolved|unresolved|withdrew|withdrawn")

    def test_the_registry_is_empty_and_ac_4_unmet(self):
        self.assertEqual(tuple(rungs.VALIDATED_INTERVAL_ESTIMATORS), ())
        self.assertEqual(self.reg["ac_4"]["status"], "UNMET")


if __name__ == "__main__":
    unittest.main(verbosity=2)
