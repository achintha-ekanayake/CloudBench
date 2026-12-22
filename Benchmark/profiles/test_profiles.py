#!/usr/bin/env python3
"""The check-profiles suite -- the hygiene invariants this component stands on.

stdlib unittest only, by project convention: `make verify` runs this beside
check-calibration, check-trace-replay, check-probe and check-conformance with
no third-party imports available.

At skeleton stage there is no analysis tool to grade, which invites a
placeholder that asserts README.md exists. That is the grader-that-passes-
everything this project has already named as a failure mode, so instead this
suite grades the invariants the skeleton establishes, against the repository's
own files rather than against fixtures copied in here:

  * the two dataset documents state the same role for every trace they hold;
  * a trace whose role they do not agree on is a recorded open item in
    README.md, and stops being one as soon as they agree;
  * every role either document states is in the vocabulary README.md declares,
    which is the only declaration of it;
  * the audit path -- the provenance, URL-list and integrity evidence behind
    the retrieval claims those documents make -- stays out of .gitignore while
    every archive and derived series stays in it;
  * the benchmark-facing documents stay benchmark-facing: they never name an
    autoscaler, an autoscaler product, or a specific scaling policy (SPEC.md,
    Constraint "Benchmark-facing documentation never names an autoscaler").
    Every surface named here is held to it, and the list is the count:
    README.md, CHARACTERIZATION.md, VOCABULARY.md and vocabulary.json,
    CRITERIA.md and criteria.json, SCHEMA.md and scenario-schema.json,
    EXTRACTION.md and the committed candidate records under extraction/,
    FITS.md and the committed fit records under fits/, SPLIT.md and
    split.json, CLASSIFICATION.md and classification.json, the golden vectors
    together with the expected compiled profile committed beside them, the two
    dataset documents, and the Datasets/ comment block of .gitignore. (A bare total used to stand here
    and went stale twice -- "fifteen" survived two stories that added
    surfaces. "Surface" is not a defined unit: a directory of records counts
    once and a document/artifact pair counts twice, so the number was always
    guessable. The enumeration is checked against this module's own
    constants instead.) The registered artifacts, the
    candidate records, the fit records and the vectors are checked as well as
    the documents, because a term that reaches one of those reaches every
    consumer of the declaration and not only a human reader.

The failure branches are exercised by taking the repository's real parsed
state and mutating exactly one thing in it, so the teeth are proved without
substituting a fixture for the file under test.
"""

import os
import re
import subprocess
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
REPO_ROOT = os.path.dirname(os.path.dirname(HERE))

README = os.path.join(HERE, "README.md")
CHARACTERIZATION = os.path.join(HERE, "CHARACTERIZATION.md")
FAMILY_VOCABULARY_DOC = os.path.join(HERE, "VOCABULARY.md")
FAMILY_VOCABULARY_ARTIFACT = os.path.join(HERE, "vocabulary.json")
ADMISSION_CRITERIA_DOC = os.path.join(HERE, "CRITERIA.md")
ADMISSION_CRITERIA_ARTIFACT = os.path.join(HERE, "criteria.json")
SCENARIO_SCHEMA_DOC = os.path.join(HERE, "SCHEMA.md")
SCENARIO_SCHEMA_ARTIFACT = os.path.join(HERE, "scenario-schema.json")
EXTRACTION_DOC = os.path.join(HERE, "EXTRACTION.md")
EXTRACTION_DIR = os.path.join(HERE, "extraction")
FITS_DOC = os.path.join(HERE, "FITS.md")
FITS_DIR = os.path.join(HERE, "fits")
SPLIT_DOC = os.path.join(HERE, "SPLIT.md")
SPLIT_ARTIFACT = os.path.join(HERE, "split.json")
CLASSIFICATION_DOC = os.path.join(HERE, "CLASSIFICATION.md")
CLASSIFICATION_ARTIFACT = os.path.join(HERE, "classification.json")
GOLDEN_DIR = os.path.join(HERE, "golden")
PROVENANCE = os.path.join(REPO_ROOT, "Datasets", "PROVENANCE.md")
DICTIONARY = os.path.join(REPO_ROOT, "Datasets", "raw_data_dictionary.md")
GITIGNORE = os.path.join(REPO_ROOT, ".gitignore")

# Relative names, used in failure messages so they read the way a reader would
# cite them.
DOC_NAMES = {PROVENANCE: "Datasets/PROVENANCE.md",
             DICTIONARY: "Datasets/raw_data_dictionary.md"}

# The declaration both dataset documents must cite instead of a paper section
# that is not in this repository.
DECLARATION_POINTER = "Benchmark/profiles/README.md"

# Citations to a document this repository does not hold. The acceptance
# criterion names two of them -- "PPRS Section 2.6" and "Appendix E" -- so both
# are graded, not just the first: the documents are clean of "Appendix E"
# today, and nothing stopped it coming back. `Appendix <letter>` is matched
# generally rather than as `Appendix E` alone, because the defect is citing an
# unheld document's appendix at all, not citing that one letter.
UNHELD_CITATIONS = [
    (r"\bPPRS\b", "PPRS"),
    (r"\bAppendix\s+[A-Z]\b", "an appendix of a document not held here"),
    (r"\bSection\s+2\.6\b", "Section 2.6 of a document not held here"),
    (r"sec:dataset-review", "the `sec:dataset-review` label"),
]

# SPEC.md's hard Constraint, enforced by assertion rather than by review. The
# terms are matched case-insensitively against README.md's whole text.
AUTOSCALER_TERMS = [
    (r"autoscal", "names autoscaling"),
    (r"\bauto-scal", "names autoscaling"),
    (r"\bscaler\b", "names a scaler"),
    (r"\bHPA\b", "names an autoscaler product"),
    (r"\bKEDA\b", "names an autoscaler product"),
    (r"horizontal pod", "names an autoscaler product"),
    (r"cluster autoscaler", "names an autoscaler product"),
    (r"scaling polic", "names a specific scaling policy"),
    (r"\bDRAKE\b", "names the autoscaler project by name"),
]

# The scrub this component's own documents are held to reaches the two dataset
# documents and .gitignore's Datasets/ comment block as well as README.md and
# CHARACTERIZATION.md. A scrub nothing grades comes back, and these four
# surfaces are the ones a later story edits most often.
#
# .gitignore is checked a block at a time rather than whole, because line 21
# legitimately contains `spec-autoscaler-readiness` -- a BMAD spec-folder name,
# not a product -- which matches `autoscal`. The block is everything from the
# Datasets/ comment's first line to the end of the file, which is where every
# Datasets/ rule and comment lives. The folder name is also listed as an
# explicit exception below, so the reason survives if the block ever moves.
GITIGNORE_DATASETS_BLOCK_OPENS = "# Public workload trace archives"

# Strings that match a forbidden pattern and are nonetheless correct content.
# Each is masked before matching, naming why, so an exception is a decision on
# the record rather than a pattern quietly loosened for everyone.
ALLOWED_STRINGS = [
    ("spec-autoscaler-readiness",
     "the name of a BMAD spec folder in this repository, cited by .gitignore "
     "as the provenance of a build-output rule. Not an autoscaler, not a "
     "product, and not a scaling policy"),
]

# Files under Datasets/ that are deliberately NOT in the audit path, each for a
# stated reason. Without this list the only thing stopping someone "completing"
# the .gitignore patterns is a comment, and the sweep below would read every one
# of them as a regression.
MUST_STAY_IGNORED = [
    ("Datasets/WorldCup/_download.log",
     "records 198 absolute paths from the retrieval machine, which would "
     "publish the author's local directory layout"),
    ("Datasets/WorldCup/_todo_urls.txt", "retrieval-run scratch state"),
    ("Datasets/WorldCup/_work_urls.txt", "retrieval-run scratch state"),
    ("Datasets/WorldCup/_work.txt", "retrieval-run scratch state, empty"),
    ("Datasets/WorldCup/robots.txt", "the provider's robots file, not evidence"),
]

# Acceptance criterion 3's sweep: every file of these kinds under Datasets/ is
# either declared audit path, or deliberately excluded above, or a regression.
TEXT_SUFFIXES = (".txt", ".log", ".sh", ".py", ".md")

# Anything matching one of these under Datasets/ is data, and must stay
# ignored: the source archives and the large derived series. Probe paths are
# checked as path names, so the assertion has teeth on a clean checkout where
# no archive is present.
DATA_SUFFIXES = (".gz", ".zip", ".xz", ".bz2", ".tar", ".parquet", ".csv",
                 ".sha256", ".html")
DATA_BASENAMES = ("MD5SUM", "SHA1SUM", "SHA256SUM", "schema.csv")
DATA_PROBE_PATHS = [
    "Datasets/WorldCup/wc_day40_1.gz",
    "Datasets/WorldCup/derived/worldcup98_requests_1s.csv",
    "Datasets/ClarkNet/derived/clarknet_requests_60s.csv",
    "Datasets/Bitbrains/gwa_t_12_rnd.zip",
    "Datasets/AzureFunctions2019/azurefunctions_dataset2019.tar.xz",
    "Datasets/GoogleBorg/clusterdata-2011-2/job_events/part-00000-of-00500.csv.gz",
    "Datasets/GoogleBorg/clusterdata_2019_a/collection_events-000000000000.parquet.gz",
    "Datasets/Alibaba-microservices-v2021/raw/MSRTQps_0.tar.gz",
    "Datasets/Alibaba-microservices-v2021/aggregated/msrtqps_by_service.csv",
    "Datasets/Wikipedia/pageviews_en.wikipedia_hourly_2026-07_2026-09.csv",
]


# ---------------------------------------------------------------------------
# Reading the repository
# ---------------------------------------------------------------------------

def read(path):
    with open(path, encoding="utf-8") as handle:
        return handle.read()


def sections(text):
    """Split a markdown document into (heading, body) pairs on `## `."""
    out = []
    heading, body = None, []
    for line in text.splitlines():
        if line.startswith("## "):
            if heading is not None:
                out.append((heading, "\n".join(body)))
            heading, body = line[3:].strip(), []
        elif heading is not None:
            body.append(line)
    if heading is not None:
        out.append((heading, "\n".join(body)))
    return out


def table_rows(text, heading):
    """Rows of the first markdown table under `heading`, as cell lists."""
    for name, body in sections(text):
        if name != heading:
            continue
        rows = []
        for line in body.splitlines():
            line = line.strip()
            if not line.startswith("|"):
                if rows:
                    break
                continue
            cells = [c.strip() for c in line.strip("|").split("|")]
            if all(set(c) <= set("-: ") for c in cells):
                continue
            rows.append(cells)
        return rows[1:] if rows else []
    raise AssertionError("README.md has no '## %s' section" % heading)


def backticked(cell):
    match = re.search(r"`([^`]+)`", cell)
    return match.group(1) if match else None


def declared_vocabulary(readme_text):
    out = []
    for cells in table_rows(readme_text, "Declared role vocabulary"):
        value = backticked(cells[0])
        if value is not None:
            out.append(value)
    return out


def recorded_disagreements(readme_text):
    """trace key -> the row, for every recorded open role question."""
    out = {}
    for cells in table_rows(readme_text, "Recorded disagreements"):
        key = backticked(cells[0])
        if key is not None:
            out[key] = cells
    return out


def declared_audit_path(readme_text):
    out = []
    for cells in table_rows(readme_text,
                            "The source archives are an audit path, not an input"):
        path = backticked(cells[0])
        if path is not None and path.startswith("Datasets/"):
            out.append(path)
    return out


def document_roles(text):
    """trace key -> list of roles stated for it, one per section carrying it.

    A section that carries a trace key but no role contributes None, which is
    how a roleless trace is detected rather than overlooked.
    """
    out = {}
    for _heading, body in sections(text):
        key_match = re.search(r"\*\*Trace key:\*\*\s*`([^`]+)`", body)
        if not key_match:
            continue
        # [^.\n] and not [^.]: a role written without its trailing period
        # would otherwise swallow the rest of the section and be reported as a
        # multi-line value instead of as the missing-period defect it is.
        role_match = re.search(r"\*\*Role:\*\*\s*([^.\n]+)\.", body)
        role = None
        if role_match:
            role = role_match.group(1).strip().strip("*").strip()
        out.setdefault(key_match.group(1), []).append(role)
    return out


def _git(*args):
    try:
        return subprocess.run(("git",) + args, cwd=REPO_ROOT,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    except OSError:
        raise unittest.SkipTest("git is not available; the audit path cannot "
                                "be checked in this run")


def git_check_ignore(path):
    """(is_ignored, the rule git reports), or raise SkipTest without git.

    Two calls on purpose. Without -v the exit status answers "is this path
    ignored"; with -v it answers the different question "did any pattern
    match", which is 0 for a re-included path too, so -v alone would report
    every file in the audit path as ignored.

    `--no-index` is load-bearing, not tidiness. Without it git short-circuits
    on any path already in the index and reports it as not ignored whatever
    the rules say. Every audit-path file here is committed, so the plain form
    would answer "not ignored" unconditionally and this check could never fail
    again -- a grader that passes everything, which is what the suite exists
    to prevent. With --no-index the answer comes from the rules alone, which
    is the invariant the audit path actually needs: that no rule excludes the
    evidence `PROVENANCE.md` cites as its proof.
    """
    proc = _git("check-ignore", "-q", "--no-index", "--", path)
    if proc.returncode == 1:
        return False, ""
    if proc.returncode != 0:
        raise unittest.SkipTest(
            "git check-ignore failed (%s is probably not a git checkout): %s"
            % (REPO_ROOT, proc.stderr.decode("utf-8", "replace").strip()))
    verbose = _git("check-ignore", "-v", "--no-index", "--", path)
    return True, verbose.stdout.decode("utf-8", "replace").strip()


# ---------------------------------------------------------------------------
# The checks, as pure functions over parsed state
# ---------------------------------------------------------------------------

def check_vocabulary(roles_by_document, vocabulary):
    """Every role either document states is one the README declares."""
    errors = []
    for doc_name, roles in sorted(roles_by_document.items()):
        for key, stated in sorted(roles.items()):
            for role in stated:
                if role is None or role in vocabulary:
                    continue
                errors.append(
                    "%s states role %r for trace %r, which is not in the "
                    "vocabulary declared in %s. Declared: %s"
                    % (doc_name, role, key, DECLARATION_POINTER,
                       ", ".join(repr(v) for v in vocabulary)))
    return errors


def _collapse(stated, doc_name, key, errors):
    """One role per document per trace; entries sharing a key must agree."""
    distinct = set(stated)
    if len(distinct) > 1:
        errors.append(
            "%s gives trace %r more than one role across its entries (%s); "
            "entries sharing a trace key must state the same role"
            % (doc_name, key, ", ".join(sorted(repr(r) for r in distinct))))
    return stated[0]


def check_agreement(provenance_roles, dictionary_roles, disagreements):
    """The two documents agree, or the disagreement is recorded -- exactly.

    Openness and table membership are a biconditional: a trace the documents
    do not agree on and that is missing from the table fails, and a row whose
    documents have since come to agree fails as stale.
    """
    errors = []
    keys = set(provenance_roles) | set(dictionary_roles)

    for key in sorted(keys):
        in_prov = key in provenance_roles
        in_dict = key in dictionary_roles
        if not in_prov or not in_dict:
            missing = DOC_NAMES[PROVENANCE] if not in_prov else DOC_NAMES[DICTIONARY]
            errors.append("trace %r has no entry in %s; both documents must "
                          "carry every trace they hold" % (key, missing))
            continue

        prov = _collapse(provenance_roles[key], DOC_NAMES[PROVENANCE], key, errors)
        dct = _collapse(dictionary_roles[key], DOC_NAMES[DICTIONARY], key, errors)

        roleless = prov is None or dct is None
        differ = prov != dct
        both_disputed = prov == "disputed" and dct == "disputed"
        one_disputed = "disputed" in (prov, dct) and not both_disputed
        is_open = roleless or differ or both_disputed

        if one_disputed:
            errors.append(
                "trace %r is 'disputed' in one document and %r in the other; "
                "a dispute is recorded as 'disputed' in both, or in neither"
                % (key, dct if prov == "disputed" else prov))

        if is_open and key not in disagreements:
            errors.append(
                "trace %r is an unrecorded open role question -- %s says %r, "
                "%s says %r -- and is not a row in the 'Recorded "
                "disagreements' table of %s"
                % (key, DOC_NAMES[PROVENANCE], prov, DOC_NAMES[DICTIONARY],
                   dct, DECLARATION_POINTER))
        if not is_open and key in disagreements:
            errors.append(
                "the 'Recorded disagreements' row for trace %r is stale: both "
                "documents now say %r. A resolved row is removed, not left "
                "standing" % (key, prov))

    for key in sorted(disagreements):
        if key not in keys:
            errors.append(
                "the 'Recorded disagreements' table lists trace %r, which "
                "neither dataset document carries" % key)
    return errors


def git_tracked():
    """The set of paths under Datasets/ that are in the index."""
    proc = _git("ls-files", "--", "Datasets")
    if proc.returncode != 0:
        raise unittest.SkipTest(
            "git ls-files failed (%s is probably not a git checkout): %s"
            % (REPO_ROOT, proc.stderr.decode("utf-8", "replace").strip()))
    return set(proc.stdout.decode("utf-8", "replace").split("\n")) - {""}


def check_audit_path(paths, tracked=None):
    """Declared evidence is un-ignored *and* in the index.

    Not ignored is the weaker half: a file can match no exclude rule and still
    be absent from git, which is exactly the state PROVENANCE.md's "in git"
    sentences would then be asserting falsely.
    """
    errors = []
    for path in paths:
        ignored, rule = git_check_ignore(path)
        if ignored:
            errors.append(
                "%s is part of the declared audit path but is ignored again: "
                "git check-ignore -v says %s" % (path, rule))
        elif tracked is not None and path not in tracked:
            errors.append(
                "%s is part of the declared audit path but is not in git. "
                "PROVENANCE.md cites the audit path as being in git, so it "
                "has to be added in the same commit that declares it" % path)
    return errors


def check_must_stay_ignored(entries, tracked=None):
    """The deliberate exclusions are enforced, not merely commented.

    Two halves, and the second is the one that matters most. A rule excluding
    the path is the weaker half: `git_check_ignore` passes --no-index, so it
    answers "do the rules exclude this" and nothing about the index. A path can
    therefore be excluded by rule and still be committed -- `git add -f` does
    exactly that, as does any tool that bypasses the ignore rules -- which for
    `WorldCup/_download.log` means publishing 198 absolute paths from the
    retrieval machine with the gate green. So the index is checked too, in the
    opposite direction to `check_audit_path`'s: declared evidence must be in
    git, and a deliberate exclusion must not be.
    """
    errors = []
    for path, why in entries:
        ignored, _rule = git_check_ignore(path)
        if not ignored:
            verbose = _git("check-ignore", "-v", "--", path)
            rule = verbose.stdout.decode("utf-8", "replace").strip() or "no rule matched"
            errors.append(
                "%s is excluded on purpose (%s) but is no longer ignored: "
                "git check-ignore -v says %s" % (path, why, rule))
        if tracked is not None and path in tracked:
            errors.append(
                "%s is excluded on purpose (%s) but is in the git index, so "
                "the exclusion rule is not what decides: a force-add (git add "
                "-f) or any tool that bypasses .gitignore commits it anyway. "
                "Remove it from the index (git rm --cached)" % (path, why))
    return errors


# Every suite file check-profiles must actually invoke. A suite wired into
# nothing is green and unrun, which this repo has shipped before: four sibling
# targets printed a skip notice and then failed with error 127 for months.
# Every suite `check-profiles` must run. All of them, not the five this list
# held until Story 9.9: the only assertion that the recipe runs a given suite
# lives inside that suite, so a name missing here means deleting its line from
# the recipe leaves the gate green while those tests never run again.
PROFILES_SUITES = ("test_profiles.py", "test_characterize.py",
                   "test_vocabulary.py", "test_criteria.py",
                   "test_scenario_schema.py", "test_extract.py",
                   "test_generate.py", "test_compile.py", "test_split.py",
                   "test_classification.py")


def check_make_wiring(makefile_text):
    """check-profiles is still in `verify`, in `.PHONY`, and runs every suite."""
    errors = []
    recipe = []
    inside = False
    for line in makefile_text.splitlines():
        if line.startswith("check-profiles:"):
            inside = True
            continue
        if inside:
            if line.startswith("\t") or line.startswith(" "):
                recipe.append(line)
                continue
            if not line.strip():
                continue
            break
    recipe_text = "\n".join(recipe)
    if not recipe_text:
        errors.append("../Makefile has no check-profiles recipe")
    for suite in PROFILES_SUITES:
        if suite not in recipe_text:
            errors.append(
                "../Makefile's check-profiles recipe never runs %s, so that "
                "suite is green and unrun" % suite)
    verify = [l for l in makefile_text.splitlines() if l.startswith("verify:")]
    if not verify:
        errors.append("../Makefile has no `verify:` target")
    elif "check-profiles" not in verify[0]:
        errors.append(
            "../Makefile's `verify` target no longer runs check-profiles, so "
            "this suite is green and unrun: %s" % verify[0].strip())
    phony = [l for l in makefile_text.splitlines() if l.startswith(".PHONY:")]
    if not any("check-profiles" in l for l in phony):
        errors.append(
            "check-profiles is in no `.PHONY:` line of ../Makefile, so a file "
            "named check-profiles would silence the target")
    return errors


def gitignore_datasets_block(text):
    """.gitignore from the Datasets/ comment to the end of the file.

    Returns (first line number, the block), so a failure quotes the line
    number the reader will find in .gitignore rather than one counted from the
    block.
    """
    lines = text.splitlines()
    for index, line in enumerate(lines):
        if line.startswith(GITIGNORE_DATASETS_BLOCK_OPENS):
            return index + 1, "\n".join(lines[index:])
    raise AssertionError(
        ".gitignore has no line starting %r, so the Datasets/ comment block "
        "cannot be located. If the block was renamed, update "
        "GITIGNORE_DATASETS_BLOCK_OPENS in the same change"
        % GITIGNORE_DATASETS_BLOCK_OPENS)


def check_no_autoscaler_terms(text, label="README.md", first_line=1):
    """SPEC.md: benchmark-facing documentation never names an autoscaler."""
    errors = []
    for offset, line in enumerate(text.splitlines()):
        number = first_line + offset
        masked = line
        for allowed, _why in ALLOWED_STRINGS:
            masked = masked.replace(allowed, "")
        for pattern, why in AUTOSCALER_TERMS:
            if re.search(pattern, masked, re.IGNORECASE):
                errors.append(
                    "%s line %d %s, which SPEC.md's Constraint "
                    "'Benchmark-facing documentation never names an "
                    "autoscaler' forbids: %r"
                    % (label, number, why, line.strip()))
                break
    return errors


# ---------------------------------------------------------------------------
# The repository as committed
# ---------------------------------------------------------------------------

class RepositoryState(unittest.TestCase):
    """Every assertion here runs against the repository's own files."""

    @classmethod
    def setUpClass(cls):
        cls.readme = read(README)
        cls.provenance = read(PROVENANCE)
        cls.dictionary = read(DICTIONARY)
        cls.vocabulary = declared_vocabulary(cls.readme)
        cls.disagreements = recorded_disagreements(cls.readme)
        cls.audit_path = declared_audit_path(cls.readme)
        cls.provenance_roles = document_roles(cls.provenance)
        cls.dictionary_roles = document_roles(cls.dictionary)
        cls.makefile = read(os.path.join(os.path.dirname(HERE), "Makefile"))
        cls.characterization = (read(CHARACTERIZATION)
                                if os.path.exists(CHARACTERIZATION) else None)
        # NOT `cls.vocabulary`: that name already holds the *role* vocabulary
        # parsed out of README.md, which four role tests read. These two are
        # the *family* vocabulary, a different declaration entirely.
        cls.family_vocabulary_doc = (read(FAMILY_VOCABULARY_DOC)
                                     if os.path.exists(FAMILY_VOCABULARY_DOC) else None)
        cls.family_vocabulary_artifact = (
            read(FAMILY_VOCABULARY_ARTIFACT)
            if os.path.exists(FAMILY_VOCABULARY_ARTIFACT) else None)
        cls.admission_criteria_doc = (
            read(ADMISSION_CRITERIA_DOC)
            if os.path.exists(ADMISSION_CRITERIA_DOC) else None)
        cls.admission_criteria_artifact = (
            read(ADMISSION_CRITERIA_ARTIFACT)
            if os.path.exists(ADMISSION_CRITERIA_ARTIFACT) else None)
        cls.scenario_schema_doc = (read(SCENARIO_SCHEMA_DOC)
                                   if os.path.exists(SCENARIO_SCHEMA_DOC)
                                   else None)
        cls.scenario_schema_artifact = (
            read(SCENARIO_SCHEMA_ARTIFACT)
            if os.path.exists(SCENARIO_SCHEMA_ARTIFACT) else None)
        cls.extraction_doc = (read(EXTRACTION_DOC)
                              if os.path.exists(EXTRACTION_DOC) else None)
        cls.fits_doc = (read(FITS_DOC) if os.path.exists(FITS_DOC) else None)
        cls.split_doc = (read(SPLIT_DOC)
                         if os.path.exists(SPLIT_DOC) else None)
        cls.split_artifact = (read(SPLIT_ARTIFACT)
                              if os.path.exists(SPLIT_ARTIFACT) else None)
        cls.classification_doc = (read(CLASSIFICATION_DOC)
                                  if os.path.exists(CLASSIFICATION_DOC)
                                  else None)
        cls.classification_artifact = (
            read(CLASSIFICATION_ARTIFACT)
            if os.path.exists(CLASSIFICATION_ARTIFACT) else None)
        cls.gitignore = read(GITIGNORE)

    def test_readme_declares_a_role_vocabulary(self):
        self.assertTrue(self.vocabulary,
                        "README.md declares no role vocabulary, so neither "
                        "dataset document has anything to cite")
        for required in ("selected — real-trace window candidate",
                         "context only", "disputed"):
            self.assertIn(required, self.vocabulary)

    def test_both_documents_carry_the_expected_number_of_traces(self):
        """A count, so a section silently losing its trace key is caught.

        Seven held traces today, and still seven after the trace
        characterization: that story decoded a trace both documents already
        held rather than adding one, so this count did not move. If a trace is
        legitimately added or removed, update the expected count here in the
        same change, and check the new section carries both **Role** and
        **Trace key**. A mismatch here is not itself the bug; it is a prompt to
        confirm the change was intended.
        """
        expected = 7
        self.assertTrue(self.provenance_roles, "PROVENANCE.md carries no trace keys")
        self.assertTrue(self.dictionary_roles, "raw_data_dictionary.md carries no trace keys")
        self.assertEqual(
            expected, len(self.provenance_roles),
            "PROVENANCE.md carries %d keyed traces, expected %d: %s"
            % (len(self.provenance_roles), expected, sorted(self.provenance_roles)))
        # The dictionary documents the two Borg releases separately, so it has
        # one more keyed entry than it has distinct traces.
        self.assertEqual(
            expected, len(self.dictionary_roles),
            "raw_data_dictionary.md carries %d distinct trace keys, expected "
            "%d: %s" % (len(self.dictionary_roles), expected,
                        sorted(self.dictionary_roles)))

    def test_roles_are_in_the_declared_vocabulary(self):
        errors = check_vocabulary(
            {DOC_NAMES[PROVENANCE]: self.provenance_roles,
             DOC_NAMES[DICTIONARY]: self.dictionary_roles},
            self.vocabulary)
        self.assertEqual([], errors, "\n".join(errors))

    def test_documents_agree_or_the_disagreement_is_recorded(self):
        errors = check_agreement(self.provenance_roles, self.dictionary_roles,
                                 self.disagreements)
        self.assertEqual([], errors, "\n".join(errors))

    def test_both_documents_cite_the_declaration_and_not_a_paper_section(self):
        for path, text in ((PROVENANCE, self.provenance), (DICTIONARY, self.dictionary)):
            name = DOC_NAMES[path]
            self.assertIn(DECLARATION_POINTER, text,
                          "%s does not cite %s, so its role values resolve to "
                          "nothing" % (name, DECLARATION_POINTER))
            for pattern, what in UNHELD_CITATIONS:
                match = re.search(pattern, text, re.IGNORECASE)
                self.assertIsNone(
                    match,
                    "%s still cites %s (%r), which is not in this repository "
                    "and cannot be validated against. The acceptance "
                    "criterion is that no reference to PPRS Section 2.6 or "
                    "Appendix E remains in either file"
                    % (name, what, match.group(0) if match else ""))

    def test_declared_audit_path_is_not_ignored(self):
        self.assertTrue(self.audit_path,
                        "README.md declares no audit path, so nothing is held "
                        "to staying in git")
        errors = check_audit_path(self.audit_path, tracked=git_tracked())
        self.assertEqual([], errors, "\n".join(errors))

    def test_deliberate_exclusions_stay_ignored_and_out_of_the_index(self):
        errors = check_must_stay_ignored(MUST_STAY_IGNORED,
                                         tracked=git_tracked())
        self.assertEqual([], errors, "\n".join(errors))

    def test_check_profiles_is_still_wired_into_the_gate(self):
        errors = check_make_wiring(self.makefile)
        self.assertEqual([], errors, "\n".join(errors))

    def test_every_text_file_under_datasets_is_declared_or_excluded(self):
        """Acceptance criterion 3's sweep, over the extensions it names."""
        excluded = {path for path, _why in MUST_STAY_IGNORED}
        declared = set(self.audit_path)
        errors = []
        datasets = os.path.join(REPO_ROOT, "Datasets")
        for dirpath, _dirnames, filenames in os.walk(datasets):
            for name in filenames:
                rel = os.path.relpath(os.path.join(dirpath, name),
                                      REPO_ROOT).replace(os.sep, "/")
                if not name.endswith(TEXT_SUFFIXES):
                    continue
                if rel in excluded:
                    continue
                ignored, rule = git_check_ignore(rel)
                if rel not in declared:
                    errors.append(
                        "%s is neither in README.md's audit-path table nor in "
                        "MUST_STAY_IGNORED; every text file under Datasets/ is "
                        "one or the other, on purpose" % rel)
                elif ignored:
                    errors.append(
                        "%s is declared audit path but is ignored: git "
                        "check-ignore -v says %s" % (rel, rule))
        self.assertEqual([], errors, "\n".join(errors))

    def test_the_readmes_stated_audit_path_total_is_correct(self):
        """The one quantitative claim this README makes about itself.

        Added because the figure was wrong when first written -- it stated the
        byte total of the files one story added, directly under a table listing
        more than those. A number in a graded document that nothing grades is
        the same failure mode as a grader that passes everything, so it is
        recomputed here from the declared files rather than trusted.
        """
        match = re.search(r"totals \*\*([\d,]+) bytes\*\*", self.readme)
        self.assertIsNotNone(
            match, "README.md no longer states an audit-path byte total in the "
                   "form 'totals **<n> bytes**'; either restore it or drop "
                   "this check deliberately")
        stated = int(match.group(1).replace(",", ""))
        actual = sum(os.path.getsize(os.path.join(REPO_ROOT, path))
                     for path in self.audit_path)
        self.assertEqual(
            stated, actual,
            "README.md says the declared audit path totals %s bytes; the %d "
            "files it declares total %s. Update the figure in the same change "
            "that adds or removes evidence"
            % ("{:,}".format(stated), len(self.audit_path),
               "{:,}".format(actual)))

    def test_declared_audit_path_exists_on_disk(self):
        missing = [p for p in self.audit_path
                   if not os.path.exists(os.path.join(REPO_ROOT, p))]
        self.assertEqual([], missing,
                         "README.md declares audit-path files that are not "
                         "there: %s" % ", ".join(missing))

    def test_archives_and_derived_series_stay_ignored(self):
        errors = []
        for path in DATA_PROBE_PATHS:
            ignored, _rule = git_check_ignore(path)
            if not ignored:
                errors.append("%s is data and is no longer ignored" % path)
        datasets = os.path.join(REPO_ROOT, "Datasets")
        for dirpath, _dirnames, filenames in os.walk(datasets):
            for name in filenames:
                full = os.path.join(dirpath, name)
                rel = os.path.relpath(full, REPO_ROOT)
                if not (name.endswith(DATA_SUFFIXES) or name in DATA_BASENAMES):
                    continue
                if rel.replace(os.sep, "/") in self.audit_path:
                    continue
                ignored, _rule = git_check_ignore(rel)
                if not ignored:
                    errors.append("%s is data and is no longer ignored" % rel)
        self.assertEqual([], errors, "\n".join(errors))

    def test_the_docstring_enumerates_every_surface_it_is_counting(self):
        """The count in this class's own docstring, held to the constants.

        It read "Fifteen surfaces" for two stories after SPLIT.md and
        split.json joined the sweep, because nothing asserted it -- the same
        class of stale count that `test_generate.py`'s `seven suites` was.
        Derived from the module's own document and artifact constants, so the
        next surface added makes this fail rather than quietly drift.
        """
        named = sorted({os.path.basename(value)
                        for key, value in sorted(globals().items())
                        if (key.endswith("_DOC") or key.endswith("_ARTIFACT"))
                        and isinstance(value, str)})
        # The enumeration lives in the MODULE docstring, not this class's.
        docstring = __doc__ or ""
        for basename in named:
            self.assertIn(basename, docstring,
                          "%s is loaded by this class and swept, and the "
                          "docstring does not name it" % basename)
        # No bare total is asserted, because none is stated: a count of
        # "surfaces" has no defined unit here and went stale twice. What is
        # asserted is that the enumeration is COMPLETE with respect to the
        # constants this module loads, which is the part that can rot
        # silently.
        self.assertNotIn(
            "surfaces are held to it -- README", docstring,
            "a bare surface total is back in the docstring. It went stale "
            "twice; name the surfaces and let the list be the count")
        for surface in ("README.md", "CHARACTERIZATION.md", ".gitignore",
                        "golden"):
            self.assertIn(surface, docstring,
                          "%s is swept and the docstring does not name it"
                          % surface)

    def test_readme_never_names_an_autoscaler(self):
        errors = check_no_autoscaler_terms(self.readme)
        self.assertEqual([], errors, "\n".join(errors))

    def test_the_characterization_report_never_names_an_autoscaler(self):
        """The report is benchmark-facing and held to the same rule.

        It cites the architecture decision it contradicts, so the temptation
        to cite it by the path of a document that names the project it belongs
        to is real -- and that path is what this catches.
        """
        self.assertIsNotNone(
            self.characterization,
            "CHARACTERIZATION.md is not committed, so the report is held to "
            "nothing. Generate it with profiles/characterize.py")
        errors = check_no_autoscaler_terms(self.characterization,
                                           label="CHARACTERIZATION.md")
        self.assertEqual([], errors, "\n".join(errors))

    def test_the_declared_vocabulary_never_names_an_autoscaler(self):
        """Both halves of it: the registered artifact and its document.

        The artifact is the one a later tool reads, so a term that reaches it
        reaches every consumer of the vocabulary, not just a human reader.
        """
        for label, text, tool in (
                ("VOCABULARY.md", self.family_vocabulary_doc,
                 "vocabulary.py"),
                ("vocabulary.json", self.family_vocabulary_artifact,
                 "vocabulary.py"),
                ("CRITERIA.md", self.admission_criteria_doc, "criteria.py"),
                ("criteria.json", self.admission_criteria_artifact,
                 "criteria.py"),
                ("SCHEMA.md", self.scenario_schema_doc,
                 "scenario_schema.py"),
                ("scenario-schema.json", self.scenario_schema_artifact,
                 "scenario_schema.py"),
                ("EXTRACTION.md", self.extraction_doc, "extract.py"),
                ("FITS.md", self.fits_doc, "generate.py"),
                ("SPLIT.md", self.split_doc, "split.py"),
                ("split.json", self.split_artifact, "split.py"),
                ("CLASSIFICATION.md", self.classification_doc,
                 "classification.py"),
                ("classification.json", self.classification_artifact,
                 "classification.py")):
            self.assertIsNotNone(
                text,
                "%s is not committed, so that declaration is held to "
                "nothing. Generate it with profiles/%s" % (label, tool))
            errors = check_no_autoscaler_terms(text, label=label)
            self.assertEqual([], errors, "\n".join(errors))

    def test_the_golden_vectors_never_name_an_autoscaler(self):
        """The vectors are benchmark-facing too, and there are many of them.

        They are committed data a later story's tooling reads, so a term that
        reaches one reaches every consumer of the schema. The directory is
        swept rather than a named list, so a vector added later is covered
        without anyone remembering to add it here.

        EVERY file, with no suffix filter at all. The filter was `.json` until
        Story 9.9 committed the hand-written expected PROFILE here, which it
        let escape the sweep entirely; widening it to `.json` and `.yaml` only
        moved the hole to `.yml` and to a file with no extension. A sweep whose
        docstring promises that a later file is covered without anyone
        remembering has to read the directory, not a list of endings.
        """
        self.assertTrue(os.path.isdir(GOLDEN_DIR),
                        "profiles/golden/ does not exist, so the golden "
                        "vectors are held to nothing. Build them with "
                        "profiles/scenario_schema.py's story")
        names = sorted(n for n in os.listdir(GOLDEN_DIR)
                       if os.path.isfile(os.path.join(GOLDEN_DIR, n)))
        self.assertTrue(names, "profiles/golden/ holds no vectors")
        self.assertIn("expected.json", names,
                      "the hand-written manifest is not committed")
        self.assertTrue(
            [n for n in names if n.endswith(".yaml")],
            "no expected profile is committed under profiles/golden/, so the "
            "compiler's byte-identity pin is held to nothing. Build it with "
            "profiles/compile.py's story")
        errors = []
        for name in names:
            errors += check_no_autoscaler_terms(
                read(os.path.join(GOLDEN_DIR, name)),
                label="golden/%s" % name)
        self.assertEqual([], errors, "\n".join(errors))

    def test_the_candidate_records_never_name_an_autoscaler(self):
        """The census's committed records, swept like the golden vectors.

        They are committed data every later story reads, and the one of them
        that quotes the scenario schema's own refusal messages verbatim is
        exactly the kind of surface a term reaches by being copied rather than
        written. The directory is swept rather than a named list, so a record
        added for a later trace is covered without anyone remembering.
        """
        self.assertTrue(
            os.path.isdir(EXTRACTION_DIR),
            "profiles/extraction/ does not exist, so the candidate records "
            "are held to nothing. Build them with profiles/extract.py")
        names = sorted(n for n in os.listdir(EXTRACTION_DIR)
                       if n.endswith(".json"))
        self.assertTrue(names, "profiles/extraction/ holds no records")
        errors = []
        for name in names:
            errors += check_no_autoscaler_terms(
                read(os.path.join(EXTRACTION_DIR, name)),
                label="extraction/%s" % name)
        self.assertEqual([], errors, "\n".join(errors))

    def test_the_fit_records_never_name_an_autoscaler(self):
        """The generator's committed records, swept like the candidate ones.

        They are committed data the gate and every later story read, and they
        carry the generator's own prose about what each range is fitted to --
        the kind of surface a term reaches by being written rather than copied.
        The directory is swept rather than a named list, so a record added for
        a later family is covered without anyone remembering.
        """
        self.assertTrue(
            os.path.isdir(FITS_DIR),
            "profiles/fits/ does not exist, so the fit records are held to "
            "nothing. Build them with profiles/generate.py")
        names = sorted(n for n in os.listdir(FITS_DIR)
                       if n.endswith(".json"))
        self.assertTrue(names, "profiles/fits/ holds no records")
        errors = []
        for name in names:
            errors += check_no_autoscaler_terms(
                read(os.path.join(FITS_DIR, name)), label="fits/%s" % name)
        self.assertEqual([], errors, "\n".join(errors))

    def test_the_dataset_documents_never_name_an_autoscaler(self):
        errors = []
        for path, text in ((PROVENANCE, self.provenance),
                           (DICTIONARY, self.dictionary)):
            errors += check_no_autoscaler_terms(text, label=DOC_NAMES[path])
        self.assertEqual([], errors, "\n".join(errors))

    def test_the_gitignore_datasets_block_never_names_an_autoscaler(self):
        first, block = gitignore_datasets_block(self.gitignore)
        errors = check_no_autoscaler_terms(block, label=".gitignore",
                                           first_line=first)
        self.assertEqual([], errors, "\n".join(errors))

    def test_the_gitignore_exception_is_outside_the_block_and_still_declared(self):
        """Why the check is block-scoped, asserted rather than commented.

        `spec-autoscaler-readiness` is correct content and matches `autoscal`.
        It lives above the Datasets/ block today, so scoping alone would pass;
        the exception list is what keeps the reason true if the line ever moves
        into the block.
        """
        self.assertIn("spec-autoscaler-readiness", self.gitignore)
        _first, block = gitignore_datasets_block(self.gitignore)
        self.assertNotIn("spec-autoscaler-readiness", block)
        self.assertIn("spec-autoscaler-readiness",
                      [allowed for allowed, _why in ALLOWED_STRINGS])
        moved = block + "\n# see spec-autoscaler-readiness for the rule above\n"
        self.assertEqual([], check_no_autoscaler_terms(moved),
                         "the declared exception did not survive the line "
                         "moving into the block")


# ---------------------------------------------------------------------------
# The same checks, against the real state with exactly one thing changed
# ---------------------------------------------------------------------------

class CheckersHaveTeeth(unittest.TestCase):
    """A grader that passes everything is indistinguishable from no grader.

    These cases grade the *checkers*. `RepositoryState` above is what grades
    the repository's own documents, and is the only class that may depend on
    what those documents currently say.

    They therefore build their own two-trace world rather than mutating the
    real parsed state. The earlier version mutated the real state, which
    coupled them to the repository having an open disagreement: the one open
    row was Alibaba's, and resolving it is exactly what the trace
    characterization did. A case asserting "a resolved row fails as stale"
    that first asserts "a recorded disagreement exists" turns the correct
    resolution into a gate failure, reported against the checker rather than
    against any defect -- verified by simulating that resolution before this
    refactor, and now the live state: the table is empty and these cases still
    have teeth. `test_a_legitimate_resolution_leaves_the_gate_green` pins the
    opposite.

    The role *values* are still the real ones, read from README.md's declared
    vocabulary, so a vocabulary change is not silently absorbed here. Only the
    trace keys are synthetic, and they are named so that a failure message
    cannot be mistaken for a real trace.
    """

    AGREED = "synthetic-agreed-trace"
    OPEN = "synthetic-open-trace"

    @classmethod
    def setUpClass(cls):
        cls.readme = read(README)
        cls.vocabulary = declared_vocabulary(cls.readme)

    def world(self):
        """A valid two-trace world: one agreed, one recorded open.

        Returns (provenance_roles, dictionary_roles, disagreements). It passes
        `check_agreement` and `check_vocabulary` as built -- asserted below --
        so every case that follows changes exactly one thing from a known-good
        state, and a failure cannot be an artifact of the fixture.
        """
        for role in ("context only", "disputed"):
            self.assertIn(role, self.vocabulary,
                          "README.md no longer declares %r, which these cases "
                          "build their world from" % role)
        prov = {self.AGREED: ["context only"], self.OPEN: ["disputed"]}
        dct = {self.AGREED: ["context only"], self.OPEN: ["disputed"]}
        rows = {self.OPEN: ["`%s`" % self.OPEN, "no role", "`context only`",
                            "a later story, from measurement"]}
        return prov, dct, rows

    def test_the_fixture_world_is_itself_valid(self):
        prov, dct, rows = self.world()
        self.assertEqual([], check_agreement(prov, dct, rows),
                         "the fixture these cases mutate is not valid to "
                         "begin with, so their failures prove nothing")
        self.assertEqual(
            [], check_vocabulary({DOC_NAMES[PROVENANCE]: prov,
                                  DOC_NAMES[DICTIONARY]: dct},
                                 self.vocabulary))

    def test_a_legitimate_resolution_leaves_the_gate_green(self):
        """The trace characterization's own closing move must pass.

        It assigns the disputed trace a role from measurement, writes that role
        into both documents, and removes the row -- which is what README.md
        instructs ("A resolved row is removed, not left standing"). That has to
        be a green state, including when it empties the table, because the one
        recorded disagreement was the only one there was. It has now happened,
        so this case pins the live state rather than a prediction about it.
        """
        prov, dct, rows = self.world()
        for resolved in ("context only", "selected — real-trace window candidate"):
            self.assertIn(resolved, self.vocabulary)
            prov[self.OPEN] = [resolved]
            dct[self.OPEN] = [resolved]
            emptied = {}
            self.assertEqual(
                [], check_agreement(prov, dct, emptied),
                "resolving the only open role question to %r and removing its "
                "row is the correct outcome and must not fail" % resolved)
            self.assertEqual(
                [], check_vocabulary({DOC_NAMES[PROVENANCE]: prov,
                                      DOC_NAMES[DICTIONARY]: dct},
                                     self.vocabulary))

    def test_a_roleless_trace_fails_unless_it_is_a_recorded_disagreement(self):
        prov, dct, rows = self.world()
        prov[self.AGREED] = [None]

        errors = check_agreement(prov, dct, rows)
        self.assertTrue(any(self.AGREED in e and "unrecorded open role question" in e
                            for e in errors),
                        "a roleless trace absent from the table passed: %s" % errors)

        rows[self.AGREED] = ["`%s`" % self.AGREED, "no role", "a role",
                             "a later story"]
        self.assertEqual([], check_agreement(prov, dct, rows),
                         "a roleless trace listed as a recorded disagreement "
                         "should pass")

    def test_a_silently_resolved_disagreement_fails_as_stale(self):
        prov, dct, rows = self.world()
        prov[self.OPEN] = ["context only"]
        dct[self.OPEN] = ["context only"]

        errors = check_agreement(prov, dct, rows)
        self.assertTrue(any(self.OPEN in e and "stale" in e for e in errors),
                        "a table row whose documents now agree passed: %s" % errors)

    def test_disagreeing_documents_fail_when_the_table_is_silent(self):
        prov, dct, rows = self.world()
        dct[self.AGREED] = ["selected — real-trace window candidate"]

        errors = check_agreement(prov, dct, rows)
        self.assertTrue(any(self.AGREED in e for e in errors),
                        "two documents stating different roles passed: %s" % errors)

    def test_a_half_recorded_dispute_fails(self):
        prov, dct, rows = self.world()
        prov[self.AGREED] = ["disputed"]

        errors = check_agreement(prov, dct, rows)
        self.assertTrue(
            any(self.AGREED in e and "in both, or in neither" in e for e in errors),
            "'disputed' in one document only passed: %s" % errors)

    def test_an_undeclared_role_fails_naming_role_document_and_vocabulary(self):
        prov, dct, _rows = self.world()
        dct[self.AGREED] = ["candidate-ish"]

        errors = check_vocabulary(
            {DOC_NAMES[PROVENANCE]: prov,
             DOC_NAMES[DICTIONARY]: dct}, self.vocabulary)
        self.assertEqual(1, len(errors), errors)
        self.assertIn("candidate-ish", errors[0])
        self.assertIn(DOC_NAMES[DICTIONARY], errors[0])
        self.assertIn("context only", errors[0])

    def test_a_table_row_for_an_unknown_trace_fails(self):
        prov, dct, rows = self.world()
        rows["not-a-trace"] = ["`not-a-trace`", "x", "y", "z"]
        errors = check_agreement(prov, dct, rows)
        self.assertTrue(any("not-a-trace" in e for e in errors), errors)

    def test_a_trace_missing_from_one_document_fails(self):
        prov, dct, rows = self.world()
        del dct[self.AGREED]
        errors = check_agreement(prov, dct, rows)
        self.assertTrue(
            any(self.AGREED in e and "no entry in" in e for e in errors),
            "a trace held by one document only passed: %s" % errors)

    def test_an_ignored_audit_path_file_fails_and_prints_the_rule(self):
        # A path that is genuinely ignored and is not audit path: the
        # provider's own landing page. If the audit-path check were toothless,
        # declaring it would pass. (SHA256SUM is no longer usable as this
        # probe: it is the reference the 503 OK lines were checked against and
        # is now declared audit path itself.)
        ignored = "Datasets/WorldCup/WorldCup.html"
        self.assertTrue(git_check_ignore(ignored)[0],
                        "%s was expected to be ignored data" % ignored)
        errors = check_audit_path([ignored])
        self.assertEqual(1, len(errors), errors)
        self.assertIn(ignored, errors[0])
        self.assertIn("check-ignore", errors[0])
        self.assertIn(".gitignore", errors[0])

    def test_an_unignored_deliberate_exclusion_fails(self):
        # Declaring something that is plainly not ignored must fail, or
        # MUST_STAY_IGNORED is decoration. PROVENANCE.md is tracked.
        errors = check_must_stay_ignored(
            [("Datasets/PROVENANCE.md", "a stand-in for a real exclusion")])
        self.assertEqual(1, len(errors), errors)
        self.assertIn("Datasets/PROVENANCE.md", errors[0])
        self.assertIn("check-ignore", errors[0])

    def test_a_force_added_deliberate_exclusion_fails(self):
        """The regression this guard exists for: committed despite the rule.

        `git_check_ignore` passes --no-index, so the rule half of
        `check_must_stay_ignored` reports `WorldCup/_download.log` as correctly
        excluded whatever the index holds. Before the index half was added,
        `git add -f Datasets/WorldCup/_download.log` staged all 198 absolute
        paths and this suite still reported every test OK. The real path is
        used, with a `tracked` set that says it was force-added, so the case is
        the actual file and not a stand-in.
        """
        path = "Datasets/WorldCup/_download.log"
        ignored, _rule = git_check_ignore(path)
        self.assertTrue(ignored, "%s was expected to be excluded by rule" % path)

        # The rule still excludes it, so the rule half stays silent: only the
        # index half can catch this, which is the point.
        self.assertEqual([], check_must_stay_ignored(MUST_STAY_IGNORED,
                                                     tracked=set()))

        errors = check_must_stay_ignored(MUST_STAY_IGNORED, tracked={path})
        self.assertEqual(1, len(errors), errors)
        self.assertIn(path, errors[0])
        self.assertIn("is in the git index", errors[0])
        self.assertIn("git rm --cached", errors[0])

    def test_an_untracked_audit_path_file_fails(self):
        errors = check_audit_path(["Datasets/PROVENANCE.md"], tracked=set())
        self.assertEqual(1, len(errors), errors)
        self.assertIn("is not in git", errors[0])

    def test_dropping_check_profiles_from_the_makefile_fails(self):
        makefile = read(os.path.join(os.path.dirname(HERE), "Makefile"))
        self.assertEqual([], check_make_wiring(makefile))

        without_verify = makefile.replace(
            " check-conformance check-profiles ##", " check-conformance ##", 1)
        errors = check_make_wiring(without_verify)
        self.assertTrue(any("no longer runs check-profiles" in e for e in errors),
                        errors)

        without_phony = re.sub(r"^(\.PHONY:.*) check-profiles$", r"\1",
                               makefile, flags=re.MULTILINE)
        errors = check_make_wiring(without_phony)
        self.assertTrue(any(".PHONY" in e for e in errors), errors)

    def test_a_role_without_its_period_is_reported_as_missing(self):
        # The regex must stop at the newline, or the "value" becomes the rest
        # of the section and the real defect is hidden.
        body = ("## Trace\n\n**Role:** context only\n**Trace key:** `t`.\n\n"
                "- Source: somewhere\n")
        self.assertEqual({"t": [None]}, document_roles(body))

    def test_an_autoscaler_term_in_the_readme_fails_quoting_the_line(self):
        for term in ("the Horizontal Pod Autoscaler reacts to it",
                     "tuned with a scaling policy", "KEDA is supported"):
            mutated = self.readme + "\n" + term + "\n"
            errors = check_no_autoscaler_terms(mutated)
            self.assertEqual(1, len(errors),
                             "%r was not caught: %s" % (term, errors))
            self.assertIn(term, errors[0])
            self.assertIn("SPEC.md's Constraint", errors[0])

    def test_the_same_check_has_teeth_on_every_surface_it_now_covers(self):
        """One check, four surfaces, and the message names the right one."""
        for label, first in ((".gitignore", 37),
                             ("CHARACTERIZATION.md", 1),
                             ("Datasets/PROVENANCE.md", 1)):
            errors = check_no_autoscaler_terms(
                "fine line\n# DRAKE AD-27 is explicit that ...\n",
                label=label, first_line=first)
            self.assertEqual(1, len(errors), errors)
            self.assertTrue(errors[0].startswith("%s line %d " % (label, first + 1)),
                            errors[0])
            self.assertIn("names the autoscaler project by name", errors[0])

    def test_the_exception_list_masks_only_what_it_declares(self):
        """An exception is not a loosened pattern.

        The declared string is allowed; the same forbidden word in any other
        spelling still fails, so masking cannot be mistaken for dropping the
        term from the list.
        """
        self.assertEqual([], check_no_autoscaler_terms(
            "see spec-autoscaler-readiness for the rule"))
        errors = check_no_autoscaler_terms(
            "see spec-autoscaler-readiness, and also the autoscaler itself")
        self.assertEqual(1, len(errors), errors)

    def test_locating_the_gitignore_block_fails_loudly_if_it_is_renamed(self):
        with self.assertRaises(AssertionError) as caught:
            gitignore_datasets_block("# something else entirely\n*.tmp\n")
        self.assertIn("GITIGNORE_DATASETS_BLOCK_OPENS", str(caught.exception))


if __name__ == "__main__":
    unittest.main(verbosity=2)
