# CCGrid 2027 abstract registration — ready to paste

> **SUPERSEDED 2026-12-25 by `ABSTRACT-JOURNAL.md`.** The CCGrid deadline (1 Dec) passed
> unsubmitted and the target is now Future Generation Computer Systems (`PLAN.md` §8b), so
> this file's deadline, page limit, track choice and **every double-blind naming
> instruction** no longer apply — FGCS is single-anonymous, and the system's real name may
> be used. The framing has also changed from standard-first to problem-first.
> **Kept for its claims-and-backing table**, which `ABSTRACT-JOURNAL.md` carries forward and
> updates, and for the record of which citations were verified at source.

**Abstract deadline: Tuesday 24 November 2026 (AoE). Full paper: Tuesday 1 December 2026
(AoE).** Notification 1 February 2027, camera-ready 16 March 2027, conference 24–27 May
2027, Dallas–Fort Worth. At least one author must register and present **in person** or the
paper is excluded from the proceedings. Submit via the CCGrid 2027 site linked from the
call for papers.

**Track: 5 — Performance Modeling, Analysis, and Optimization**, which lists *benchmarking*
among its topics outright (Track 2 covers autoscaling as resource management, but see the
framing note below: this paper's subject is the benchmark, not the autoscaler).

**Format, and how it differs from the lapsed ICPE plan:** **10 pages including references,
figures and tables** — ICPE's 10 excluded references, so roughly 1.5–2 pages of content has
to go. **IEEE conference template**, not ACM double-column. Review is **double-blind**. The
final version may purchase up to 2 extra pages, excluding references, to address reviewer
comments.

---

## Naming under double-blind review — read before pasting

CCGrid 2027 is double-blind. The project's public repository sits at a URL containing the
author's name, so:

- **Do not use the name "CloudBench" in the submission.** It is already publicly
  attributable — a search ties it to the repository and therefore to you. Use a neutral
  placeholder and restore the real name once the paper is accepted.
- The title and abstract below use **no system name at all**, which is the cleanest option
  and costs nothing at abstract-registration time.
- The artifact link in the full paper must be an anonymized mirror
  (anonymous.4open.science, or a scrubbed Zenodo deposit with commit metadata and
  `Co-Authored-By` lines stripped).
- Note the difference from the ICPE plan: CCGrid's 2 extra pages are for *reviewer
  comments*, not de-anonymization. De-anonymizing has to fit the existing budget.

---

## Title

> **Ready Is Not Capacity: A Behavioral Conformance Contract for Kubernetes Benchmark
> Applications**

Alternates, if you prefer a plainer register:

- Specifying the Benchmark: A Five-Interface Conformance Contract for Kubernetes Benchmark Applications
- What Benchmark Applications Should Be Required to Expose, and Why It Changes Measurements

---

## Abstract — primary (paste this)

> Kubernetes benchmark applications are measured constantly and specified never. A study
> that compares schedulers, autoscalers, or root-cause analysis methods across several
> applications writes one adapter per application, and each adapter embeds undocumented
> assumptions about what the application can be asked and what its answers mean. Published
> work shows the consequences: in three of the most widely used benchmark applications, a
> third to a half of services carry no distributed tracing by default, and one carries none
> at all; separate papers disagree on how many services a given application even contains,
> and on whether one of them is instrumented; and benchmark-side lifecycle properties have
> been shown to degrade autoscaler performance, with no mechanism by which an application
> can declare or vary them.
>
> We specify what a Kubernetes benchmark application must expose: five fixed interfaces —
> metadata, metrics, workload, lifecycle and fault — under a two-layer conformance model
> that judges an operation by whether it has its declared effect rather than by whether it
> exists at the expected name, and that reports a profile of separate values instead of a
> single score. A reference implementation serves as the contract's existence proof, and the
> same service ported to four language runtimes against one unchanged contract shows that
> fixing the interface does not constrain internals.
>
> The contract makes measurable a property existing benchmark applications cannot express:
> the interval between a pod reporting readiness and that pod actually carrying its share of
> offered load. We measure this gap across four runtime classes from a corpus of controlled
> runs with published admission criteria, find that it spans an order of magnitude, and audit
> the apparatus against established methodological principles for reproducible cloud
> performance evaluation.

256 words. If the form caps it, paste the short version below instead (213 words) — it keeps
every claim and drops only the elaboration. Neither version fits a hard 200-word cap; if you
hit one, cut the first paragraph's second sentence (the adapter-per-application clause),
which costs 29 words and no claim.

### Abstract — short version (213 words), if the form caps it

> Kubernetes benchmark applications are measured constantly and specified never. A study
> comparing schedulers, autoscalers, or root-cause analysis across several applications
> writes one adapter per application, each embedding undocumented assumptions about what the
> application can be asked and what its answers mean. Published work shows the consequences:
> in three of the most widely used benchmark applications a third to a half of services carry
> no distributed tracing by default, and one carries none at all; separate papers disagree on
> how many services a given application contains; and benchmark-side lifecycle properties
> have been shown to degrade autoscaler performance, with no mechanism by which an
> application can declare or vary them.
>
> We specify what such an application must expose: five fixed interfaces — metadata, metrics,
> workload, lifecycle and fault — under a two-layer conformance model that judges an
> operation by whether it has its declared effect rather than by its name, and reports a
> profile of values instead of a single score. A reference implementation is the contract's
> existence proof; the same service ported to four language runtimes against one unchanged
> contract shows that fixing the interface does not constrain internals. The contract makes
> measurable a property existing applications cannot express — the interval between a pod
> reporting readiness and that pod carrying its share of offered load — which we measure
> across four runtime classes and find spans an order of magnitude.

**Why this version claims no autoscaler result.** The discriminating probe (§6 of
`OUTLINE.md`) is not yet run, and an abstract registered on 24 November cannot promise a
figure that does not exist on 1 December. Everything asserted above is already measured.

### Optional addition — only if the §6 probe lands before 1 December

Append to the third paragraph:

> We then show that an off-the-shelf autoscaler's behaviour changes measurably when only the
> declared startup dynamics change, which is evidence that a benchmark application unable to
> declare or vary this property cannot support a fair comparison of the tools that consume
> it.

This describes the probe's *design and its benchmark-side conclusion*, never a ranking
between autoscalers — see the framing note.

---

## Framing note — carry this into every sentence of the paper

Decision B3, settled 2026-11-18: **the benchmark is the subject throughout.** Autoscalers
appear only as instruments demonstrating that the benchmark discriminates. No sentence may
read as a comparison between autoscalers; the three-autoscaler study (HPA on CPU, KEDA on a
Prometheus request-rate trigger, and a predictive/RL scaler) is a second paper. This keeps
the paper consistent with `docs/00-locked-definition-v3.md` §1, which stays at v3.

Decision C: the project's own delay-aware-autoscaler motivation stays out entirely. The
introduction motivates from published literature only.

---

## Keywords / topics to select at submission

Benchmarking; benchmark suites; microservices; container orchestration; Kubernetes; cloud
performance evaluation; performance measurement; reproducibility; autoscaling (as
application area only).

---

## Claims the abstract makes, and what backs each one

Checked before registration so nothing here is a promise we cannot keep.

| Claim | Backing | State |
| --- | --- | --- |
| Five fixed interfaces, two-layer conformance, profiles-not-scores | `docs/00-locked-definition-v3.md`, `docs/01-standard.md` | Done |
| Reference implementation satisfies the contract | Epics 1–6 and 8, all stories closed | Done |
| One service ported to three further runtimes | Story 8.6 — Java/Spring Boot, Node, Python, each passing `conformance.sh` | Done |
| Ready-to-warmed gap measurable per runtime | Stories 8.5/8.12 recorder + `warmjudge`; Story 8.7 presets | Done |
| Gap spans an order of magnitude | 26.2s / 215.6s / 377.1s across Go-like / Node-like / JVM-like | Done — 16 citable runs |
| Live and replayed readings of that gap agree | Retro item 59 closed: round index, empty-tick judging, stamped cadence; pinned by a writer-to-reader round-trip test | Done — merged `420e112` |
| Corpus has published admission criteria | `runs/citable.txt` ledger; `check-run.py` rule set, all three served-load floors now pinned by value | Done — items 62, 63 closed |
| Published disagreement on service counts | Online Boutique **11** (TORAI, arXiv 2604.13522) vs **12** (BARO, arXiv 2405.09330); Sock Shop **15** vs **11** | Verified — traced to primary papers |
| Tracing blind spots across three benchmark applications | **TORAI §4.1, FSE 2026** (Proc. ACM Softw. Eng. 3, FSE130, DOI 10.1145/3808137), read at source: Online Boutique **7 of 11** instrumented (4 blind spots); Sock Shop **not instrumented at all**; Train Ticket **27 of 64** (37 blind spots) | Verified verbatim — peer-reviewed, not a preprint |
| Papers disagree on whether Sock Shop has tracing | TORAI says uninstrumented **by default**; FastFI (arXiv 2601.14800) says it employs OpenTracing. Present as a disagreement, not as a settled fact | Verified both sides; FastFI still to be read at source |
| ~~Train Ticket reported as 41 vs 68 services~~ | **68 RETRACTED — no source found.** TORAI gives **64**; an autoscaling paper gives **41** | Corrected to 41 vs 64 |
| Lifecycle properties degrade autoscaler outcomes | Dashtbani & Tahvildari, arXiv 2510.02585 — **full text read**: six named autoscalers on Sock-Shop; Carts needed ~5 min to initialize; KHPA scaled out with no external workload | Verified — strong citation |
| Methodological-principles audit | SPEC-RG / Papadopoulos et al. eight principles | To do |
| Off-the-shelf autoscaler as a discriminating probe | HPA chart renders and is unit-tested (`e024011`), never run against a cluster | To do — gates the optional sentence only |

**Both paper-blocking repo items are now closed.** Epic 8 retro items 62 (pin all three
served-load floors by value) and 63 (state the statistic each floor sits on) landed on
`development` in `420e112`; item 59's live-vs-replay divergences went with them. No figure
in the abstract above now rests on an unpinned number.

One architect call remains open and is disclosure-only for this paper: the 0.5 floor was
calibrated on whole-run average rates and is also applied to a single windowed round, a
higher-variance statistic. Stated in `reset.go`'s own comment; re-measuring per statistic,
or widening the Go reading to a multi-round mean, is deferred.
