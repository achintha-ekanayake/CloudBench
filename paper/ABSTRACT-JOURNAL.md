# Title and abstract — FGCS, problem-first

**Status:** draft, 2026-12-25. **Supersedes `abstract.md`**, which was written for CCGrid's
double-blind abstract registration. Target: Future Generation Computer Systems (Elsevier,
Q1), regular research article, submission target 31 January 2027. Framing, scope and venue:
`OUTLINE-JOURNAL.md` and `PLAN.md` §8b.

**The naming caveat is retired.** FGCS is single-anonymous and IC2E is single-blind, so
**the system's real name may be used** and the artifact can point at the real repository.
Every instruction in `abstract.md` about placeholders, anonymous mirrors and scrubbed Zenodo
deposits no longer applies to either target.

---

## Title

> **Ready Is Not Capacity: Measured Problems in Kubernetes Benchmark Applications, and a
> Benchmark Built to Address Them**

Alternates:

- What Benchmark Applications Cannot Declare: Startup Dynamics, Autoscaler Evaluation, and a Benchmark That Fixes Both
- Choosing a Benchmark Application for Autoscaler Evaluation: What Goes Wrong, and a Benchmark Designed Around It
- Ready Is Not Capacity: Declaring Startup Dynamics in Kubernetes Benchmark Applications

The lead title is preferred because the colon does the framing work: a measured problem on
the left, an artefact answering it on the right. "Ready is not capacity" is the paper's
sharpest finding and the one a reader will remember.

---

## Abstract — primary draft (254 words)

> Selecting a benchmark application to evaluate a Kubernetes autoscaler is treated as a
> matter of taste, and published evidence shows it is not. Across the most widely used
> benchmark applications, a third to a half of services carry no distributed tracing by
> default and one carries none at all; separate papers disagree on how many services a given
> application contains, and on whether one of them is instrumented at all; offered and served
> load are routinely conflated; a single service-level metrics scrape silently under-reads
> any service running more than one replica; and application-side lifecycle properties have
> been shown to degrade autoscaler performance, with no mechanism by which an application can
> declare or vary them. A study built on such an application cannot state what it measured,
> and results across studies are therefore not comparable.
>
> We report each of these problems, then present a Kubernetes benchmark application designed
> around them. It exposes five fixed interfaces — metadata, metrics, workload, lifecycle and
> fault — judged by whether an operation has its declared effect rather than by whether it
> exists at the expected name, and reports a profile of separate values rather than a single
> score. Porting one service to four language runtimes against one unchanged interface shows
> that fixing what an application exposes does not constrain how it is built. The design
> makes measurable a property existing applications cannot express: the interval between a
> pod reporting readiness and that pod carrying its share of offered load, which spans an
> order of magnitude across four runtime classes.

### Paragraph 3 — add once the KEDA cells are measured (+74 words)

> Varying only that declared property, with the workload replayed identically, changes the
> measured behaviour of two off-the-shelf autoscalers: the readiness-to-capacity interval
> separates by a factor of sixty-one between warm-up settings, while two other declared
> measures do not separate at all. A benchmark application unable to declare or vary startup
> dynamics cannot support a comparison of the tools that consume it, and cannot report which
> of its own measures a given comparison is sensitive to.

**Do not paste this paragraph until the six KEDA cells exist.** The 61x figure and the two
nulls are measured (HPA, 2 arms x 3 repeats, `matrix-20261214T142353Z.json`); the
*two-autoscaler* claim is not. Until then the sentence must say "an off-the-shelf
autoscaler", singular.

### Optional closing sentence — the honesty clause

> We report two properties the design does not deliver: latency at the resolutions this
> workload produces, and automated conformance checking.

Unusual in an abstract and worth considering anyway. It pre-empts the two weakest points
before a reviewer finds them, and it signals the paper's convention — unproven is not a pass
— in one sentence. Decide at submission; it costs 20 words.

---

## What the abstract deliberately does not claim

- **No ranking between autoscalers.** It says their behaviour *changes*, never that one is
  better. A ranking from one kind cluster on one machine is not defensible and buys nothing.
- **No "standard".** The word does not appear. The paper presents a benchmark designed
  around measured problems, not a rule others must follow — see `OUTLINE-JOURNAL.md`'s
  framing section for why that is the stronger claim.
- **No delay-aware-autoscaler motivation.** Decision C. That motivation belongs to the IC2E
  2027 paper, where the scaler itself is the contribution.
- **No Evaluator.** It does not exist. Conformance is demonstrated by construction.

---

## Keywords

Benchmarking; benchmark applications; microservices; Kubernetes; container orchestration;
autoscaling; cloud performance evaluation; performance measurement; reproducibility;
startup latency.

---

## Claims, and what backs each one

Carried forward from `abstract.md` and updated for the journal's scope. Checked so nothing
here is a promise that cannot be kept.

| Claim | Backing | State |
| --- | --- | --- |
| Five fixed interfaces, effect-based conformance, profiles not scores | `docs/00-locked-definition-v3.md`, `docs/01-standard.md` | Done |
| The benchmark satisfies its own interface contract | Epics 1–6 and 8, all stories closed; E1 live run 2026-12-14 | Done — but **4 of 5 T1 rows PASS**, one UNPROVEN; state which |
| One service ported to three further runtimes | Story 8.6 — Java/Spring Boot, Node, Python, each passing `conformance.sh` | Done |
| Ready-to-capacity interval measurable per runtime | Stories 8.5/8.12 recorder + `warmjudge`; Story 8.7 presets | Done |
| That interval spans an order of magnitude | 26.2 s / 215.6 s / 377.1 s across Go-like / Node-like / JVM-like | Done — 16 citable runs |
| Live and replayed readings of the interval agree | Retro item 59: round index, empty-tick judging, stamped cadence | Done — merged |
| Corpus has published admission criteria | `runs/citable.txt`; `check-run.py`, all three served-load floors pinned by value | Done — items 62, 63 merged |
| Published disagreement on service counts | Online Boutique 11 (TORAI) vs 12 (BARO, arXiv 2405.09330); Sock Shop 15 vs 11; Train Ticket 41 vs 64 | Verified at source |
| Tracing blind spots across three applications | TORAI §4.1, FSE 2026 (Proc. ACM Softw. Eng. 3, FSE130): Online Boutique 7 of 11; Sock Shop not instrumented at all; Train Ticket 27 of 64 | Verified verbatim, peer-reviewed |
| Papers disagree on whether Sock Shop has tracing | TORAI: uninstrumented by default; FastFI (arXiv 2601.14800): employs OpenTracing. **Present as a disagreement** | Both sides verified; FastFI still to read at source |
| Lifecycle properties degrade autoscaler outcomes | Dashtbani & Tahvildari, arXiv 2510.02585, read in full — six autoscalers on Sock Shop; carts ~5 min to initialize; KHPA scaled out with no external workload | Verified — strong citation |
| Offered and served load are conflated | Four separate counters, never forced equal | Done — §6.3(b) |
| Single scrape under-reads a multi-replica service | Per-pod scrape vs static ClusterIP at 3 replicas | Done — §6.3(a) |
| One autoscaler's behaviour changes with declared startup dynamics | HPA on CPU, 2 arms x 3 repeats, all six cells admitted, comparability PASSed; interval 6.30 s vs 384.36 s, no overlap; two other measures do not separate | **Done 2026-12-14** |
| **Two** autoscalers' behaviour changes | 6 KEDA cells at `off` / `jvm-like` x 3 | **To do** — gates paragraph 3's plural |
| Methodological-principles audit reported in the paper | SPEC-RG / Papadopoulos et al. eight principles, `rubrics.md` + TSE paper in `references/` | **To do** |
| Latency fidelity | — | **Explicitly not delivered** — Story 10.1 histogram artifact, first bucket edge 5 ms |
| Automated conformance checking | — | **Explicitly not delivered** — no Evaluator |

**Two rows are deliberately negative.** They are Table T0's "NOT fixed" entries and they must
survive into the paper. A reviewer who finds either unaided stops trusting the rest; a
reviewer who is told both trusts the other fourteen.
