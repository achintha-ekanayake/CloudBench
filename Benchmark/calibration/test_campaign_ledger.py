#!/usr/bin/env python3
"""The Phase 2a campaign ledger: the conduct evidence the driver log holds
and the committed run directories do not."""
import json
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import campaign_ledger


class TheLedgerCarriesNoPath(unittest.TestCase):
    """The reason it exists. The driver log embeds absolute home paths, which
    carry the operator's username, so the log is not committed."""

    def test_the_committed_ledger_has_no_absolute_path(self):
        p = campaign_ledger.OUT
        if not os.path.exists(p):
            self.skipTest("no ledger built yet")
        with open(p) as fh:
            txt = fh.read()
        for bad in ("/home/", "/Users/", "C:\\\\"):
            self.assertNotIn(bad, txt,
                             "a path leaked into the ledger; the ledger "
                             "exists precisely to avoid that")

    def test_a_path_in_the_log_does_not_reach_the_ledger(self):
        with tempfile.TemporaryDirectory() as d:
            log = os.path.join(d, "campaign-phase2a-x.log")
            with open(log, "w") as fh:
                fh.write(
                    "[16:19:09Z] attempt 1/24  go  20261225T161909Z-go-r1\n"
                    "events:  /home/someone/secret/path/file.jsonl\n"
                    "  exit=0\n"
                    "  counted host transitions so far: 0\n")
            led = campaign_ledger.build(log)
        self.assertNotIn("/home/", json.dumps(led))
        self.assertEqual(led["attempts_started"], 1)


class TheLedgerRecordsWhatOnlyTheLogKnows(unittest.TestCase):

    def _log(self, body):
        d = tempfile.mkdtemp()
        p = os.path.join(d, "campaign-phase2a-x.log")
        with open(p, "w") as fh:
            fh.write(body)
        return p

    def test_a_nonzero_exit_is_recorded_not_dropped(self):
        led = campaign_ledger.build(self._log(
            "[16:19:09Z] attempt 1/24  go  A\n  exit=0\n"
            "[16:49:09Z] attempt 2/24  python  B\n  exit=3\n"))
        self.assertEqual(led["attempts_started"], 2)
        self.assertEqual(led["clean_exits"], 1)
        self.assertEqual(led["nonzero_exits"], [2],
                         "a failed attempt is evidence and must survive")

    def test_a_skipped_attempt_is_recorded_with_its_reason(self):
        led = campaign_ledger.build(self._log(
            "[16:19:09Z] attempt 1/24  go  A\n  SKIPPED: control plane down\n"))
        self.assertEqual(led["skipped"], [1])
        self.assertEqual(led["attempts"][0]["skipped"], "control plane down")

    def test_an_attempt_without_a_run_directory_is_flagged(self):
        """An attempt the log records but that left nothing on disk is a real
        finding. Checked against the filesystem, not against the log."""
        led = campaign_ledger.build(self._log(
            "[16:19:09Z] attempt 1/24  go  20261225T999999Z-go-nonexistent\n"
            "  exit=0\n"))
        self.assertEqual(led["missing_run_directory"], [1])

    def test_a_real_attempt_resolves_to_its_directory(self):
        if not os.path.isdir(os.path.join(campaign_ledger.HERE, "runs")):
            self.skipTest("no runs directory")
        import glob
        real = sorted(glob.glob(os.path.join(
            campaign_ledger.HERE, "runs", "*-validation-r1*")))
        if not real:
            self.skipTest("no phase 2a run on disk")
        rid = os.path.basename(real[0])
        led = campaign_ledger.build(self._log(
            "[16:19:09Z] attempt 1/24  go  %s\n  exit=0\n" % rid))
        self.assertEqual(led["missing_run_directory"], [])

    def test_the_stopping_rule_state_is_carried_per_attempt(self):
        led = campaign_ledger.build(self._log(
            "[16:19:09Z] attempt 1/24  go  A\n  exit=0\n"
            "  counted host transitions so far: 0\n"
            "[16:49:09Z] attempt 2/24  python  B\n  exit=0\n"
            "  counted host transitions so far: 2\n"))
        self.assertEqual(
            [a["counted_transitions_after"] for a in led["attempts"]], [0, 2])

    def test_the_last_attempt_is_not_lost(self):
        """The parser flushes on the next header; without a final flush the
        last attempt would vanish -- and the last one is the one that ends
        the campaign."""
        led = campaign_ledger.build(self._log(
            "[16:19:09Z] attempt 1/24  go  A\n  exit=0\n"
            "[16:49:09Z] attempt 2/24  python  B\n  exit=0\n"))
        self.assertEqual(led["attempts_started"], 2)
        self.assertEqual(led["attempts"][-1]["attempt"], 2)


if __name__ == "__main__":
    unittest.main(verbosity=2)
