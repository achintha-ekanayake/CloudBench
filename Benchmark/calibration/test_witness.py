#!/usr/bin/env python3
"""Story 10.4c, P1/P2: the witness and the two MME terms."""
import contextlib
import io
import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import records
import regime
import witness

_RAISED = set()
_orig = witness.Refusal.__init__


def _track(self, key, detail=""):
    _RAISED.add(key)
    _orig(self, key, detail)


witness.Refusal.__init__ = _track


# --- test isolation, verified rather than assumed -------------------------
#
# A case that replaces a module attribute must put it back. The first draft
# of the singleton-regime case patched THREE attributes and restored two,
# leaving `regime.window_mean` bound to a stub returning 1.0 for every run.
# Nothing failed: every case loaded after it then measured a corpus in which
# all runs sit at one level, which changes the numbers without touching any
# assertion about text. A leak that only moves figures is invisible unless
# something checks for the leak itself, so two things do.
#
# 1. `_patched` drives the save and the restore off ONE tuple, so they
#    cannot name different attributes.
# 2. `tearDownModule` compares every patchable attribute against the object
#    bound at import, which fails loudly if any case restores nothing.
_PATCHABLE = (
    (records, "admissible_runs"),
    (records, "_run_record"),
    (records, "_comparable_series"),
    (regime, "window_mean"),
    (regime, "classify"),
)
_PRISTINE = tuple((mod, name, getattr(mod, name)) for mod, name in _PATCHABLE)


@contextlib.contextmanager
def _patched(*targets):
    """Replace (module, name, value) triples, restoring all of them."""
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
            "a case replaced these and did not restore them, so every later "
            "case measured a corpus it did not declare: " + ", ".join(leaked))
    missing = sorted(set(witness.REFUSAL_KEYS) - _RAISED)
    if missing:
        raise AssertionError(
            "declared refusal keys that no case raises: " + ", ".join(missing))
    extra = sorted(_RAISED - set(witness.REFUSAL_KEYS))
    if extra:
        raise AssertionError(
            "raised but undeclared, so no consumer can enumerate them: "
            + ", ".join(extra))


class TheHodgesLehmannShiftIsWhatItClaims(unittest.TestCase):

    def test_it_is_the_median_of_all_pairwise_differences(self):
        # pre (1,2), during (5,6) -> diffs 4,3,5,4 -> sorted 3,4,4,5 -> 4.0
        self.assertEqual(witness.hl_shift([1, 2], [5, 6]), 4.0)

    def test_it_is_signed(self):
        """A falling level must read negative. An absolute value here would
        make warm-up and saturation the same observation -- the exact
        conflation the researcher directed against."""
        self.assertLess(witness.hl_shift([5, 6], [1, 2]), 0)
        self.assertGreater(witness.hl_shift([1, 2], [5, 6]), 0)

    def test_it_is_not_the_difference_of_means(self):
        """The discriminating case: one excursion moves a mean difference
        and must not move this. If someone replaces it with
        mean(during)-mean(pre), this fails."""
        pre = [1.0, 1.0, 1.0, 1.0, 1.0]
        during = [2.0, 2.0, 2.0, 2.0, 100.0]
        self.assertEqual(witness.hl_shift(pre, during), 1.0)
        mean_diff = (sum(during) / 5) - (sum(pre) / 5)
        self.assertGreater(mean_diff, 19.0, "the fixture must discriminate")

    def test_an_empty_segment_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            witness.hl_shift([], [1.0])
        self.assertEqual(c.exception.key,
                         "a_segment_is_shorter_than_the_declared_size")
        with self.assertRaises(witness.Refusal):
            witness.hl_shift([1.0], [])


class ThePercentileFollowsTheProjectConvention(unittest.TestCase):

    def test_it_is_exact_nearest_rank_not_interpolated(self):
        v = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]
        # ceil(0.95*10) = 10 -> the 10th value
        self.assertEqual(witness.percentile(v, 95), 10)
        # ceil(0.50*10) = 5 -> the 5th value, NOT 5.5
        self.assertEqual(witness.percentile(v, 50), 5)

    def test_it_returns_a_member_of_the_series(self):
        v = [0.1, 0.9, 7.3]
        for pct in (1, 33, 50, 95, 100):
            self.assertIn(witness.percentile(v, pct), v)

    def test_an_empty_series_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            witness.percentile([], 95)
        self.assertEqual(c.exception.key,
                         "a_percentile_of_an_empty_series_is_undefined")


class TheShamSlidesAtTheDeclaredSizes(unittest.TestCase):

    def test_the_placement_count_is_the_window_arithmetic(self):
        series = list(range(240))
        p = witness.sham_placements(series)
        self.assertEqual(len(p), 240 - 100 - 15 + 1)

    def test_an_undisturbed_flat_series_yields_zero_wobble(self):
        self.assertEqual(set(witness.sham_placements([3.0] * 200)), {0.0})

    def test_every_value_is_absolute(self):
        """F is a floor on |shift|: a descending series must not cancel an
        ascending one."""
        series = [float(200 - i) for i in range(200)]
        self.assertTrue(all(v >= 0 for v in witness.sham_placements(series)))
        self.assertTrue(any(v > 0 for v in witness.sham_placements(series)))

    def test_a_series_too_short_for_one_placement_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            witness.sham_placements([1.0] * 114)
        self.assertEqual(c.exception.key,
                         "the_series_is_too_short_for_one_placement")
        # 115 is exactly one placement and must be admitted.
        self.assertEqual(len(witness.sham_placements([1.0] * 115)), 1)

    def test_the_segment_sizes_are_the_proposal_s(self):
        """Fixed by the proposal, not tuned here: the sham comparison is
        only size-matched if these are the real injections' sizes."""
        self.assertEqual(witness.PRE_SAMPLES, 100)
        self.assertEqual(witness.DURING_SAMPLES, 15)


class TheBetweenRunFloorTakesTheLargestRegimeSpread(unittest.TestCase):

    def test_it_takes_the_largest_spread_not_the_largest_regime(self):
        """The retrospective selection the proposal removed. Graded on the
        real corpus: go's S comes from regime B at n=7, the SMALLER regime,
        because its spread is larger."""
        s = witness.between_run_floor("go")
        self.assertEqual(s["regime"], regime_b())
        self.assertEqual(s["n"], 7)
        other = [v for r, v in s["spreads"].items() if r != s["regime"]]
        self.assertTrue(other, "the fixture needs two regimes")
        self.assertGreater(s["S"], max(o["spread"] for o in other))
        self.assertGreater(max(o["n"] for o in other), s["n"],
                           "the discarded regime must be the LARGER one, or "
                           "this case does not discriminate")

    def test_it_publishes_that_a_smaller_regime_is_a_lower_bound(self):
        """A range is not comparable across regimes of different n."""
        self.assertTrue(witness.between_run_floor(
            "go")["smaller_regimes_are_lower_bounds"])

    def test_an_unknown_runtime_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            witness.between_run_floor("rust")
        self.assertEqual(c.exception.key,
                         "a_runtime_has_no_admissible_clean_run")


def regime_b():
    return regime.REGIME_B


class TheWithinRunFloorRestsOnTwoControls(unittest.TestCase):

    def test_it_publishes_one_between_run_degree_of_freedom(self):
        """With two controls the between-run component of F has one d.f.,
        which is why the proposal withdrew the ~5% test reading."""
        f = witness.within_run_floor("go")
        self.assertEqual(f["controls"], 2)
        self.assertEqual(f["between_run_degrees_of_freedom"], 1)
        self.assertFalse(f["is_a_test"],
                         "F must not be published as a test")

    def test_an_unknown_runtime_is_refused(self):
        with self.assertRaises(witness.Refusal) as c:
            witness.within_run_floor("rust")
        self.assertEqual(c.exception.key,
                         "a_runtime_has_no_admissible_negative_control")

    def test_the_placement_count_follows_from_the_committed_series(self):
        """The discrepancy with the proposal, asserted rather than
        described: the committed controls carry 240 comparable samples, so
        126 placements each and 252 per runtime. The proposal's 86 and 172
        imply a 200-sample series that the records do not contain."""
        f = witness.within_run_floor("go")
        self.assertEqual(f["placements"], 252)
        for rid, n in f["placements_per_run"].items():
            self.assertEqual(n, 126, rid)
            self.assertEqual(len(records._comparable_series(rid)), 240, rid)
        self.assertNotEqual(f["placements"], 172)


class TheNegativeControlsAreSelectedByWhatTheyDeclare(unittest.TestCase):
    """The run id is a naming convention. The conditions are the selector."""

    def test_every_selected_control_declares_the_intervention(self):
        for rt in ("go", "python"):
            ids = witness._control_ids(rt)
            self.assertEqual(len(ids), 2, rt)
            for rid in ids:
                conds = records.run_conditions(records._run_record(rid))
                self.assertIn("intervention-control", conds, rid)
                self.assertIn("magnitude-0", conds, rid)

    def test_the_run_id_is_not_consulted(self):
        """The discriminating case: ids and declarations disagree. A
        `"control0" in run_id` selector picks the injected run and drops the
        real control, so it fails here and the declared one passes."""
        planted = {
            "x-instability-control0-r9": "intervention-A,magnitude-80",
            "x-instability-quiet-r1": "intervention-control,magnitude-0",
        }
        with _patched(
                (records, "admissible_runs", lambda c, r=None: sorted(planted)),
                (records, "_run_record",
                 lambda rid: {"conditions": planted[rid]})):
            self.assertEqual(witness._control_ids("go"),
                             ["x-instability-quiet-r1"])

    def test_a_control_declaring_a_non_zero_magnitude_is_refused(self):
        """A control injects nothing. One that declares a magnitude is a
        contradiction, and pooling it into F would put a real disturbance
        into the undisturbed wobble F is made of."""
        with _patched(
                (records, "admissible_runs", lambda c, r=None: ["x"]),
                (records, "_run_record",
                 lambda rid: {"conditions":
                              "intervention-control,magnitude-20"})):
            with self.assertRaises(witness.Refusal) as c:
                witness._control_ids("go")
        self.assertEqual(c.exception.key,
                         "a_negative_control_declares_a_non_zero_magnitude")

    def test_a_corpus_of_only_injected_runs_has_no_control(self):
        with _patched(
                (records, "admissible_runs", lambda c, r=None: ["x"]),
                (records, "_run_record",
                 lambda rid: {"conditions": "intervention-A,magnitude-20"})):
            with self.assertRaises(witness.Refusal) as c:
                witness.within_run_floor("go")
        self.assertEqual(c.exception.key,
                         "a_runtime_has_no_admissible_negative_control")


class TheMinimumMeaningfulEffectIsTheMaximumOfBoth(unittest.TestCase):

    def test_it_is_the_maximum_and_names_the_binding_term(self):
        for rt in ("go", "python"):
            m = witness.mme(rt)
            self.assertEqual(m["MME"], max(m["F"], m["S"]))
            self.assertEqual(m["binding_term"],
                             "S" if m["S"] >= m["F"] else "F")

    def test_both_runtimes_are_bound_by_the_between_run_term(self):
        """The substantive reading: MME is set by run-to-run variation of
        the published figure, not by within-run wobble. If this flips, the
        proposal's "binding term" column is wrong."""
        for rt in ("go", "python"):
            m = witness.mme(rt)
            self.assertEqual(m["binding_term"], "S")
            self.assertEqual(m["binding_reading"], "between-run")

    def test_the_ordering_between_runtimes_holds(self):
        """go delivered nothing comparable to python's shifts: python's MME
        measures 9.08x go's. A margin is asserted rather than that figure,
        because the claim under test is the ordering, not the ratio."""
        self.assertGreater(witness.mme("python")["MME"],
                           witness.mme("go")["MME"] * 5)

    def test_the_margin_by_which_S_binds_is_not_an_order_of_magnitude(self):
        """The corrected claim. An earlier draft said S bound "by more than an
        order of magnitude in each case"; the measured margins are 4.91x (go)
        and 2.58x (python), and python's is not even half an order. Asserted
        against the published ratios, and with the upper bound the retired
        wording asserted, so restoring it fails here."""
        for rt, published in (("go", 4.91), ("python", 2.58)):
            m = witness.mme(rt)
            ratio = m["S"] / m["F"]
            self.assertAlmostEqual(ratio, published, places=2)
            self.assertLess(ratio, 10.0,
                            "%s: S binds by %.2fx, which is not an order of "
                            "magnitude" % (rt, ratio))

    def test_the_f_discrepancy_still_moves_no_published_figure(self):
        """What licenses leaving the discrepancy with the proposal
        unreconciled: S binds under the PROPOSAL's F as well as under the
        recomputed one, so MME = max(F, S) is the same figure either way.
        That conclusion rests on the ordering, which survives the corrected
        margins -- it never needed an order of magnitude."""
        for rt, proposal_f in (("go", 0.000376), ("python", 0.006245)):
            m = witness.mme(rt)
            self.assertGreater(m["S"], m["F"])
            self.assertGreater(m["S"], proposal_f)
            self.assertEqual(max(proposal_f, m["S"]), m["MME"])

    def test_every_mme_is_provisional_and_says_why(self):
        """The reason is Story 10.4b's NOT ESTABLISHED. A later story that
        finalises MME without settling that has reintroduced the hole."""
        for rt in ("go", "python"):
            m = witness.mme(rt)
            self.assertTrue(m["provisional"])
            self.assertIn("NOT ESTABLISHED", m["provisional_reason"])
            self.assertIn("regime B was never reached",
                          m["provisional_reason"])

    def test_nothing_here_reads_a_threshold(self):
        """The axis must not be circular with the gate under test."""
        with open(witness.__file__) as fh:
            src = fh.read()
        for banned in ("thresholds/", "p95LatencyMs", "warmjudge",
                       "Judge", "steadinessState"):
            self.assertNotIn(banned, src,
                             "the magnitude axis must not read a threshold "
                             "or a gate verdict: found %r" % banned)


class TheMagnitudeAxisDividesTheWitnessByTheMme(unittest.TestCase):
    """Story 10.4d. Until it, `WITNESS.md` recorded this axis as implemented
    and nothing divided the two: `hl_shift` and `mme` both existed and no
    function joined them."""

    @staticmethod
    def _m(value, reason="because"):
        return {"runtime": "synthetic", "MME": value, "F": value, "S": value,
                "binding_term": "S", "binding_reading": "between-run",
                "provisional": True, "provisional_reason": reason}

    def test_it_is_the_shift_over_the_mme(self):
        a = witness.magnitude_in_mme_units(0.6, "synthetic", self._m(0.2))
        self.assertAlmostEqual(a["magnitude_mme_units"], 3.0)

    def test_it_measures_the_real_corpus_when_no_mme_is_passed(self):
        """The `measured` argument is a cache, not an override: omitting it
        must measure the runtime rather than return nothing."""
        a = witness.magnitude_in_mme_units(witness.mme("go")["MME"], "go")
        self.assertAlmostEqual(a["magnitude_mme_units"], 1.0)
        self.assertEqual(a["MME_ms"], witness.mme("go")["MME"])

    def test_the_provisional_reason_travels_verbatim(self):
        a = witness.magnitude_in_mme_units(0.6, "go")
        self.assertTrue(a["provisional"])
        self.assertEqual(a["provisional_reason"], witness.PROVISIONAL_REASON)

    def test_an_mme_that_is_not_positive_is_refused_rather_than_dividing(self):
        """`not x > 0` is false for zero, for a negative AND for NaN, and the
        key said "zero" for all three -- so a negative MME, which inverts the
        axis so that a larger effect reads as a smaller magnitude, was
        reported as a zero one. The key now covers what the predicate
        covers, and the detail names all three failure modes."""
        for value in (0.0, -0.2, float("nan")):
            with self.assertRaises(witness.Refusal) as c:
                witness.magnitude_in_mme_units(0.6, "synthetic",
                                               self._m(value))
            self.assertEqual(c.exception.key,
                             "an_mme_is_not_a_positive_number", value)
        detail = c.exception.detail
        for mode in ("infinitely many units", "inverts the axis", "NaN"):
            self.assertIn(mode, detail)

    def test_a_measured_mme_for_another_runtime_is_refused(self):
        """The mismatch the `measured` parameter's own use case invites: a
        sweep holds ONE `measured` dict and loops over rungs, and
        `magnitude_in_mme_units(0.05, "go", mme("python"))` returned a block
        labelled `go` carrying python's MME -- nine times go's -- against a
        docstring promising "it is not an override". The cache is now
        checked against the runtime it is used for."""
        with self.assertRaises(witness.Refusal) as c:
            witness.magnitude_in_mme_units(0.05, "go", witness.mme("python"))
        self.assertEqual(c.exception.key,
                         "a_measured_mme_is_for_another_runtime")
        self.assertIn("'python'", c.exception.detail)
        self.assertIn("'go'", c.exception.detail)
        # The discriminating half: the matching runtime still goes through,
        # so this is a mismatch check and not a ban on the parameter.
        ok = witness.magnitude_in_mme_units(0.05, "python",
                                            witness.mme("python"))
        self.assertEqual(ok["runtime"], "python")
        self.assertEqual(ok["MME_ms"], witness.mme("python")["MME"])


class TheReportStatesTheLimits(unittest.TestCase):

    def test_it_says_every_value_is_provisional(self):
        import io
        buf = io.StringIO()
        witness.report(out=buf)
        text = buf.getvalue()
        self.assertIn("EVERY MME ABOVE IS PROVISIONAL", text)
        self.assertIn("NOT ESTABLISHED", text)
        self.assertIn("MEASUREMENT, not a test", text)

    def test_it_refuses_a_runtime_it_cannot_measure(self):
        import io
        buf = io.StringIO()
        witness.report(out=buf, runtimes=("rust",))
        self.assertIn("REFUSED", buf.getvalue())


class TheRegimeFewerThanTwoRefusalExists(unittest.TestCase):
    """The last declared key, reached by a corpus with a singleton regime."""

    def test_a_regime_with_one_run_cannot_give_a_spread(self):
        with _patched((records, "admissible_runs", lambda c, r=None: ["one"]),
                      (regime, "window_mean", lambda rid: 1.0),
                      (regime, "classify", lambda v, rt: "A")):
            with self.assertRaises(witness.Refusal) as c:
                witness.between_run_floor("go")
            self.assertEqual(c.exception.key,
                             "a_regime_carries_fewer_than_two_runs")

    def test_the_patch_helper_restores_every_attribute_it_replaced(self):
        """The isolation check itself, exercised rather than trusted. This is
        the case the first draft's try/finally would have failed."""
        before = [getattr(mod, name) for mod, name in _PATCHABLE]
        with _patched(*[(mod, name, lambda *a, **k: None)
                        for mod, name in _PATCHABLE]):
            for (mod, name), was in zip(_PATCHABLE, before):
                self.assertIsNot(getattr(mod, name), was,
                                 "%s was not patched, so this proves nothing"
                                 % name)
        for (mod, name), was in zip(_PATCHABLE, before):
            self.assertIs(getattr(mod, name), was)


class TheDocumentMatchesTheTool(unittest.TestCase):

    DOC = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                       "WITNESS.md")

    def setUp(self):
        if not os.path.exists(self.DOC):
            self.skipTest("WITNESS.md absent")
        with open(self.DOC) as fh:
            self.flat = " ".join(fh.read().split())

    def test_every_published_figure_recomputes(self):
        for rt in ("go", "python"):
            m = witness.mme(rt)
            for key in ("F", "S", "MME"):
                self.assertIn("%.6f" % m[key], self.flat,
                              "WITNESS.md does not carry %s's %s"
                              % (rt, key))

    def test_the_published_placement_counts_recompute(self):
        f = witness.within_run_floor("go")
        self.assertIn("**%d** placements per run" % 126, self.flat.replace(
            "**126** placements", "**126** placements"))
        self.assertIn(str(f["placements"]), self.flat)

    def test_the_document_still_states_the_provisionality(self):
        self.assertIn("MME cannot be finalised", self.flat)
        self.assertIn("NOT ESTABLISHED", self.flat)
        self.assertIn("Unresolved limitations", self.flat)

    def test_the_published_margins_recompute_and_the_claim_is_retired(self):
        """Computing the ratio is not publishing it. These are read out of
        the committed document, and the retired wording is asserted absent so
        it cannot drift back in beside the corrected figures."""
        for rt in ("go", "python"):
            m = witness.mme(rt)
            self.assertIn("%.2fx" % (m["S"] / m["F"]), self.flat,
                          "WITNESS.md does not carry %s's S/F margin" % rt)
        # The retired phrase survives in the document exactly once, as a
        # quotation inside its own retraction. Asserting it absent would be
        # satisfied by deleting the correction; asserting it bound to the
        # denial is what actually holds.
        retired = "by more than an order of magnitude in each case"
        self.assertEqual(self.flat.count(retired), 1)
        self.assertIn('said S bound "%s"; it does not' % retired, self.flat)

    def test_the_document_says_how_controls_are_selected(self):
        """The selector is a declaration, not a naming convention, and the
        document has to say so or a later story restores the substring."""
        self.assertIn("intervention-control", self.flat)
        self.assertIn("naming convention", self.flat)

    def test_the_overstated_axis_row_is_corrected(self):
        """Story 10.4d. The row read a bare `implemented` while no function
        existed, so the correction has to be readable in the document and the
        retired wording must not come back alone beside it."""
        self.assertIn("declared at 10.4c, implemented at 10.4d", self.flat)
        self.assertIn("overstated what had shipped", self.flat)
        self.assertIn("magnitude_in_mme_units", self.flat)

    def test_the_fourth_run_class_row_is_corrected(self):
        self.assertIn("added at 10.4d", self.flat)
        self.assertNotIn("| **blocked, by choice** |", self.flat)
        self.assertIn("no member on disk", self.flat)

    def test_the_header_says_it_is_generated_and_must_not_be_edited(self):
        """The reverse of what this case asserted for one commit. There was
        no `--write` then, so the header said hand-written; there is one now,
        so the header must say so and the hand-written explanation must be
        gone -- a document that says "hand-written" while a generator
        overwrites it invites an edit that the next gate run silently
        destroys."""
        self.assertIn("**Generated by `witness.py --write`. Do not edit: "
                      "`check-calibration` regenerates it and compares.**",
                      self.flat)
        self.assertNotIn("Hand-written", self.flat)
        self.assertNotIn("there is no `--write` to regenerate this document",
                         self.flat)

    def test_the_committed_document_is_what_the_tool_renders(self):
        """Byte for byte, the gate's own comparison."""
        with open(self.DOC) as fh:
            self.assertEqual(fh.read(), witness.render())

    def test_the_bare_invocation_refuses_a_falsified_document(self):
        """The gate, driven: a document that differs by one character must
        exit non-zero naming `--write`, not merely print a summary. The
        committed file is never written -- the stand-in replaces the reader,
        not the file."""
        falsified = witness.render().replace("0.001930", "0.001931", 1)
        self.assertNotEqual(falsified, witness.render())
        out, err = io.StringIO(), io.StringIO()
        real = witness.committed_document
        witness.committed_document = lambda: falsified
        try:
            with contextlib.redirect_stdout(out), \
                    contextlib.redirect_stderr(err):
                rc = witness.main([])
        finally:
            witness.committed_document = real
        self.assertEqual(rc, 1)
        self.assertIn("--write", err.getvalue())
        self.assertEqual(out.getvalue(), "",
                         "a refusing gate must not also print an ok line")

    def test_the_bare_invocation_passes_on_the_committed_document(self):
        """The discriminating half of the case above: the same code path,
        unfalsified, exits 0. Without it the refusal could be unconditional."""
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            rc = witness.main([])
        self.assertEqual(rc, 0, err.getvalue())
        self.assertIn("every MME PROVISIONAL", out.getvalue())

    def test_the_human_summary_is_still_reachable(self):
        """`report()` is not what the Makefile runs any more -- a summary
        cannot refuse a stale document -- but nothing that wants it loses
        it."""
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            rc = witness.main(["--summary"])
        self.assertEqual(rc, 0)
        self.assertIn("EVERY MME ABOVE IS PROVISIONAL", out.getvalue())

    def test_no_table_figure_is_typed_into_the_renderer(self):
        """The measured-values table must come from the measuring functions.
        Proved by injecting a stand-in `mme` whose figures DIFFER and
        asserting the rendered table moved with it: a renderer carrying its
        own literals would render the committed figures regardless."""
        real = witness.mme

        def standin(rt, *a, **k):
            m = dict(real(rt))
            m["F"], m["S"], m["MME"] = 0.111111, 0.222222, 0.222222
            m["S_detail"] = dict(m["S_detail"], regime="Z", n=99)
            m["binding_term"], m["binding_reading"] = "Q", "sideways"
            return m

        witness.mme = standin
        try:
            moved = " ".join(witness.render().split())
        finally:
            witness.mme = real
        for figure in ("0.111111", "0.222222", "regime Z, n=99", "Q, sideways"):
            self.assertIn(figure, moved,
                          "%r is typed into the renderer, not measured"
                          % figure)
        for committed in ("0.001930 ms", "regime B, n=7"):
            self.assertNotIn(committed, moved)

    def test_the_renderer_invents_no_registered_artifact(self):
        """A `witness.json` with its own content hash would be a second thing
        to keep in step, and the requirement is a generated document."""
        self.assertFalse(os.path.exists(
            os.path.join(os.path.dirname(self.DOC), "witness.json")))
        self.assertFalse(hasattr(witness, "ARTIFACT"),
                         "an ARTIFACT path is how a registered artifact "
                         "starts; this module generates a document only")
        with open(witness.__file__) as fh:
            src = fh.read()
        # The substring appears once, in the comment saying there is no such
        # file; what must be absent is a WRITE of one and any content hash.
        self.assertNotIn('open(ARTIFACT', src)
        self.assertNotIn("content_hash", src)
        self.assertNotIn("content_sha256", src)

    def test_the_document_sends_a_rung_reader_to_the_rung_artifact(self):
        self.assertIn("RUNGS.md", self.flat)
        self.assertIn("AC-4 is UNMET", self.flat)
        self.assertIn("UNDECIDABLE", self.flat)

    def test_the_document_states_the_discrepancy(self):
        """Removing this section would make the figures look like the
        proposal's when they are not."""
        self.assertIn("do not match the proposal", self.flat)
        self.assertIn("moves no published figure", self.flat)


if __name__ == "__main__":
    unittest.main(verbosity=2)
