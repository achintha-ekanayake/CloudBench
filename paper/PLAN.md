# CloudBench Paper Plan

**Status:** superseded in part, 2026-12-25. Two conference deadlines lapsed unused
(ICPE research track 16 Nov, CCGrid 1 Dec) with no submission either time. The venue is
now a **Q1 journal** as recorded in §8b; `OUTLINE.md`'s 10-page inclusive budget is
superseded with it. §§1–6 of this document remain current as analysis.

---

## 0. The deadline that drives everything

ICPE 2027 (18th ACM/SPEC Int. Conf. on Performance Engineering, Gothenburg, May 24–28 2027)
is the natural venue: SPEC-affiliated, and its call explicitly lists *"benchmark suites,
investigative benchmarks, benchmark synthesis, benchmark workload generation"* as topics.
Its dates, verified on the official important-dates page today:

| Milestone | Date (AoE) |
|---|---|
| Research track **abstract** | **Monday, 9 November 2026 — today** |
| Research track **full paper** | **Monday, 16 November 2026** |
| Notification | 25 January 2027 |
| Camera-ready | 12 March 2027 |

Fallbacks on the same conference if the 16 Nov paper is not credible:

| Track | Deadline | Fits |
|---|---|---|
| Emerging Research | 1 Feb 2027 | Shorter, earlier-stage version of the same work |
| Data Challenge | 31 Jan 2027 | The 48-run calibration corpus as a released dataset |
| Poster / Demo | 8 Feb 2027 | The Reference Benchmark as a demo |
| Artifact Evaluation | pairs with an accepted research paper | Target this once the paper lands |

Track rules: 10 pages excluding references and appendices, ACM double-column,
**double-anonymous**, HotCRP. Paper types are Regular Research or
Empirical/Experience/Reproduction/Case-Study (EERCS).

**Immediate consequence.** An abstract costs an hour and commits us to nothing;
not registering one forecloses the venue entirely. Recommendation: register today,
then decide on 12 Nov whether the full paper is real. See §7.

**Context.** This is final-year research project work. The supervisor knows about the ICPE
target and is a **co-author**. The thesis deliverable is due well after March 2027, so the
paper sprint does not compete with it.

**Authorship and account.** Register under the university email, with the **supervisor as
corresponding author** in HotCRP — their institutional account persists past graduation,
which matters because notification is 25 Jan and camera-ready 12 Mar 2027, and the ACM
eRights form goes to the corresponding author. Check whether the institution is an **ACM
Open** participant before camera-ready: if so, the open-access charge may be fully covered,
and eligibility follows the corresponding author's affiliation. The supervisor also needs to
declare their own PC conflicts in HotCRP.

**Double-anonymous consequence, part 1 — the co-author trap.** A supervisor typically has
prior publications near this topic, and citing any of them as "our prior work" or "we
previously showed" deanonymizes the submission immediately. Every reference to the
supervisor's own work must be third person. Audit this explicitly before submitting: list
the supervisor's publications in benchmarking, autoscaling or cloud performance, and check
each citation's phrasing.

**Double-anonymous consequence, part 2.** `github.com/achintha-ekanayake/CloudBench` is public
and carries the author's name in the URL, 217 commits of authored history, and
`Co-Authored-By` lines. The submission must cite an anonymized artifact
(anonymous.4open.science, or a scrubbed Zenodo drop) and refer to this project's own
prior docs in the third person. This is a real task, not a formality.

---

## 1. What the paper claims

### The problem, in the literature's own words

The strongest available statement of CloudBench's problem is already published, in a
pattern-based microservice benchmarking paper: benchmarking microservice applications is
hard because *each application requires its own custom benchmark and benchmark
implementation due to interface heterogeneity*. Every autoscaler, scheduler, or RCA study
that wants to use Online Boutique **and** Sock Shop **and** Train Ticket writes three
adapters, and each adapter embeds undocumented assumptions about what the app can be
asked and what its numbers mean.

The empirical evidence that this is not hypothetical, also already published:

- **Instrumentation is absent or partial, per-app, and it is measured.** TORAI (FSE 2026,
  Proc. ACM Softw. Eng. 3, Article FSE130) reports, for the default deployments: Online
  Boutique **7 of 11** services traced — 4 blind spots; **Sock Shop not instrumented at
  all**, so no service call graph can be built from it; Train Ticket **27 of 64** — 37 blind
  spots. Read at source, §4.1 p. 11.
  *Sharper still:* FastFI (arXiv 2601.14800) says Sock Shop employs OpenTracing. Present the
  **disagreement** rather than either claim alone — two papers cannot agree on whether a
  benchmark application has tracing, and nothing forces it to declare which is true of the
  deployment under test. That is this section's thesis in one example.
- **Papers disagree on what the apps even are.** Sock Shop is reported with 15 services in
  one paper and 11 in another; Online Boutique with 12 (BARO, arXiv 2405.09330) and 11
  (TORAI) — by two papers sharing two authors. Train Ticket with 41 and 64. Results across
  studies are therefore not comparable, and nobody notices because nothing forces the app to
  state its own topology. *(Corrected 2026-11-19: "41 and 68" — no source for 68 was found.)*
- **Benchmark-side lifecycle properties silently dominate autoscaler results.** Dashtbani
  and Tahvildari (arXiv 2510.02585) apply **six named autoscalers** (KHPA, HEAT, SHOWAR,
  Fixed-PID, MicroScaler, PBScaler) to Sock-Shop's `/login` chain and find that
  initialization overhead, metrics instrumentation, resource limits, and health checks — all
  *application* properties — degrade autoscaler performance. Carts needed ~5 minutes to
  initialize; JVM startup CPU made KHPA scale out with no external workload present. Their
  conclusion is that lifecycle-aware engineering is required. They do not propose a contract
  that would make those properties declared and controllable. That gap is our paper.
  **⚠ They also already observe that pods report Ready before they can serve load, and
  mitigate it with probes.** So §1 must not claim the phenomenon is unnoticed — only that no
  contract makes it declarable, variable or comparable. See `related-work.md` for the exact
  wording to use.

### The contribution

1. **A Standard** — five fixed interfaces (Metadata, Metrics, Workload, Lifecycle, Fault)
   that a Kubernetes benchmark application must expose, with a two-layer conformance model:
   Layer 1 pass/fail *behavioral* conformance (an operation conforms by having its declared
   effect, not by existing at the right name), Layer 2 a *profile* of separate values,
   never a single score.
2. **A Reference Benchmark** — a Go implementation that is the Standard's existence proof:
   the claim "these five interfaces can be fixed without constraining internals" needs a
   witness, not an assertion.
3. **Evidence the Standard constrains interfaces without constraining internals** — the same
   service ported to Java/Spring Boot, Node and Python against one unchanged contract, with
   the four runtimes' measured warm-up behaviour differing by an order of magnitude while
   the contract holds.
4. **A measurable the Standard makes available and existing benchmarks cannot express** —
   the **Ready-to-warmed gap**: the interval between a pod reporting Ready and that pod
   actually carrying its share of offered load. Measured here at 26s / 216s / 377s for
   Go-like / Node-like / JVM-like startup classes.
5. **A case study showing the gap changes what an autoscaler study concludes** (§3, E4).

### The one-sentence pitch

> Benchmark applications are measured constantly and specified never; we give them a
> behavioral contract, prove it implementable across four runtimes, and show that one
> benchmark-side property the contract exposes — the delay between a pod being Ready and
> being useful — moves autoscaler results enough to change their ranking.

---

## 2. How benchmark papers are actually written (structural analysis)

Read across DeathStarBench (Gan et al., ASPLOS'19), TeaStore (von Kistowski et al.,
MASCOTS'18, pp. 223–236), µBench (Detti et al.), ScalerEval (arXiv 2504.08308) and
RCAEval (arXiv 2412.17015), benchmark papers converge on one shape:

| § | Move | What it must do | Our material |
|---|---|---|---|
| 1 | **Motivation by inadequacy** | Name what existing benchmarks cannot do *for a named research activity*. Never "we built a thing." | Interface heterogeneity; the 7/11-and-0 instrumentation finding; the service-count disagreements |
| 2 | **Requirements, stated before the design** | Derive requirements from the gap so the design is answerable to something. This is the move that separates a benchmark paper from a tool paper. | Jim Gray's four criteria (relevance, portability, simplicity, scalability) + the SPEC-RG 8 reproducibility principles as the stated rubric |
| 3 | **Design** | Architecture, service graph, what is fixed vs free | The five interfaces; AD-1 control/data-plane split; profiles-not-scores |
| 4 | **Implementation** | Enough to be reproducible; language/deployment choices justified | Go, Helm single chart, Prometheus per-pod scrape, kind pinned node image |
| 5 | **Characterization** | Measure *the benchmark itself* — show it behaves as claimed and is sensitive to the thing it claims to vary | Calibration corpus: 48 runs, 16 citable, 4 runtimes, presets with provenance |
| 6 | **Case studies / utility** | 2–3 short studies where the benchmark *enables* a result you could not otherwise get. TeaStore's three cases (model extraction, multi-tier autoscaling, energy) are the template to copy | E2–E4 below |
| 7 | **Related work** | Position against both benchmark *apps* and benchmark *harnesses* | §4 |
| 8 | **Limitations** | Explicit and unflinching — reviewers trust a paper that names its own holes | §5 |
| 9 | **Availability** | Artifact, DOI, how to re-run | Anonymized artifact + 48-run corpus |

Two lessons worth stealing specifically:

- **TeaStore's "distinct performance traits" argument.** TeaStore justifies each of its five
  services by the *different* performance behaviour it contributes (Auth does password
  hashing; Persistence wraps the DB; Recommender is CPU-bound). The services exist to be
  distinguishable, not to be realistic. Our four-runtime catalog port is the same argument
  made sharper: identical contract, identical workload, measured warm-up differing 14×.
- **µBench's critique of fixed demo apps.** µBench's whole motivation is that fixed apps are
  good for realism and bad for sensitivity analysis, so it *generates* apps with controlled
  parameters. We should cite this approvingly and then distinguish: µBench parameterizes the
  *topology*; we fix the *interface* and parameterize the *startup dynamics*. Both are
  reactions to the same rigidity; they compose rather than compete.

---

## 3. Evaluation design

Five experiments. **E1–E3 and E5 are largely already measured** — the calibration corpus
exists (48 runs on disk, 16 admitted as citable by `check-run.py`, provenance ledgered in
`runs/citable.txt`). **E4 is entirely new work** and is the schedule risk.

### E1 — Conformance (existence proof)
All five interfaces exercised end to end against a live kind cluster: Metadata returns
internally consistent declared data; Metrics reports offered rate and served throughput as
*distinct* values from separate counters; `set_rate` visibly moves the offered rate;
`scale` visibly moves the replica count; `inject`/`clear` is observable and reversible.
*Status: the Reference Benchmark's own stated success signal; needs a clean scripted run
and a results table.*

### E2 — Portability without internal constraint
The `catalog` service in Go, Java/Spring Boot, Node and Python, each passing the same
`conformance.sh` contract check against the Go original as oracle. Report per-runtime
first-capacity fraction and Ready-to-warmed gap: **0.97 / 26.2s (Go, 3 reps, bound),
0.53 / 215.6s (Node, 5 reps), 0.11 / 377.1s (JVM, 5 reps)**, Python corroborating the fast
class ~18.5s faster than the Go-like preset declares.
*This is the paper's cleanest result and it is already in hand.*

### E3 — Measurement fidelity the Standard forces
Three sub-results, each a case where the Standard's contract catches something a
conventional benchmark reports wrongly:
- **Per-pod truth.** A single static ClusterIP scrape under-reads any service above one
  replica. Scale to 3 under known load; compare summed per-pod served rate against the
  generator's achieved rate, tolerance from a measured baseline.
- **Offered ≠ served.** Four distinct values from four counters, never forced equal.
- **Ready ≠ able.** The sharpest anecdote we own: a cold JVM pod taking 100% of 200 req/s
  saturates, blows its 1s `/healthz` budget, and is **killed by its own liveness probe** —
  while reporting Ready throughout. Any autoscaler study on a JVM app without a warm-up
  ladder is measuring probe-induced churn and calling it scaling behaviour.

### E4 — Autoscaler case study (NEW — the money shot)
**Design:** 3 autoscalers × 3 startup-delay presets × 3 repetitions = 27 runs.

- *Autoscalers:* (a) Kubernetes HPA on CPU — the universal baseline, and the reason Story
  8.2 put CPU requests on the domain Deployments; (b) KEDA driven by a Prometheus
  request-rate trigger; (c) one more — VPA, or a published predictive/RL scaler if one can
  be stood up in the time.
- *Treatment:* the warm-up dial at `off`, `go-like`, and `jvm-like`. Same application, same
  contract, same offered-load profile; only the declared startup dynamics change.
- *Load:* the profile runner's named ramp/hold/spike primitives, one fixed profile across
  all cells, replayed identically (and verified identical by the trace-replay check).
- *Measures:* SLO violation time, over- and under-provisioning integral, scaling-action
  count, and the Ready-to-warmed gap the scaler was blind to.

**The hypothesis we expect to confirm:** autoscaler ranking is not invariant to the
benchmark's startup delay. A reactive CPU-threshold scaler that looks adequate at `off`
should degrade sharply at `jvm-like`, because it adds replicas that report Ready, get
counted as capacity, and are not yet carrying load — so it under-provisions while
believing it over-provisioned. If this holds, it is a finding about **benchmarks**, not
about HPA: it says a benchmark that cannot declare or vary its startup delay cannot
support a fair autoscaler comparison, which is exactly what the Standard fixes.

**Framing guard (see Decision B).** In this paper the autoscalers are *instruments*, not
subjects. The Standard's own scope says it never evaluates the consumer of a benchmark.
We report autoscalers only as a probe that demonstrates the benchmark discriminates; we do
not claim to rank HPA against KEDA as a contribution.

### E5 — Reproducibility
Audit the whole apparatus against the SPEC-RG / Papadopoulos et al. (IEEE TSE 2019,
SPEC-RG-2019-03) eight methodological principles, and report the audit *in the paper* —
few published cloud studies do, which makes doing it a differentiator rather than
housekeeping. Supporting evidence we already have: pinned kind node image, no registry,
measured-not-chosen tuning values, a `citable.txt` admission ledger that names and excludes
superseded runs with reasons, and the trace-replay check.

---

## 4. Related work — the three shelves

Full annotated bibliography in `related-work.md`. The positioning in brief:

**Shelf 1 — benchmark applications.** DeathStarBench, TeaStore, Train Ticket, Sock Shop,
Online Boutique, µSuite. *We are not a competing application.* We are the contract they
would each have to satisfy, and the Reference Benchmark exists only to prove the contract
satisfiable. Say this early and explicitly or reviewers will read us as a seventh demo app.

**Shelf 2 — autoscaler evaluation harnesses. This is where the real collision is.**
- **ScalerEval** (arXiv 2504.08308, Xie/Wang/Luo/Yong/Tan/Li, Apr 2025) — "automated and
  consistent evaluation testbed for auto-scalers in microservices," core interfaces for
  *implementing autoscalers* plus one-click evaluation, demonstrated on Online Boutique and
  Sock Shop. **It is the mirror image of us and must be confronted head-on:** ScalerEval
  standardizes the *autoscaler* side and takes the benchmark app as given; we standardize
  the *application* side and take the autoscaler as given. Their design implicitly assumes
  benchmark apps are interchangeable; E4 is the experiment showing they are not. It is a
  4-page preprint with no related-work comparison, which leaves room for a fuller treatment.
- **ContinuumBench** (arXiv 2609.08946) — nine controllers including deployed HPA and KEDA
  policies, multi-seed, cloud-edge, joint autoscaling *and placement*. The most
  methodologically serious comparison in this space; cite as the standard to meet on
  experimental rigour, distinguish on scope.
- **NimbusGuard** (arXiv 2604.11017) — HPA vs KEDA vs DQN under one load pattern,
  single-run. Cite as evidence the comparison is being attempted without a benchmark-side
  contract; its single-run scope is the weakness our E4 repetitions answer.

**Shelf 3 — benchmark methodology.** Jim Gray's four criteria (relevance, portability,
simplicity, scalability) from the Benchmark Handbook as the stated rubric §2 is answerable
to; Papadopoulos et al. for reproducibility; µBench for the fixed-app critique;
"Benchmark Requirements for Microservices Architecture Research" as the closest prior
requirements-level work. RCAEval as a sibling pattern — a benchmark defined by the
telemetry contract it guarantees, for a different research activity.

---

## 5. Limitations to state in the paper

Reviewers will find these; naming them first is worth more than hiding them.

- **One cluster, one machine, kind.** No multi-node provisioning, no node autoscaler, no
  real cloud. Node provisioning delay is explicitly out of scope; only pod-level events are
  recorded.
- **p95 carries no signal at the calibrated rate.** At 200 req/s every runtime's latencies
  fall inside the metrics middleware's first histogram bucket, so warm detection rests on
  served-rate-per-CPU alone. Finer buckets would be a frozen-contract change. Say so.
- **Presets encode the CPU knob only**, and a ramp table is the monotonic envelope of a
  curve that is not monotonic.
- **`go-like` is a bound, not a mean** — 3 reps, ±30s, and Python sits ~18.5s faster than it
  declares.
- **The warm baseline is load-dependent**, which is why calibration scales 2→3 rather than
  1→2 and uses a median authority over two already-warm pods. A single-pod stored baseline
  is a fallback, not the reference. This is a subtle methodological point and a reviewer who
  spots it unaided will not trust the rest; put it in the paper.
- **No seeded arrival process** — open-loop pacing, `set_rate` unbounded above.
- **The Evaluator does not exist.** Layer 1 conformance is checked by scripting and manual
  inspection, not by the tool the Standard specifies. The paper must present conformance as
  demonstrated-by-construction, and the Evaluator as stated future work. Do not imply a
  tool that is one `README.md`.
- **Three live-vs-replay divergences** are open from the Epic 8 retrospective and two
  measurement floors are pinned by nothing. These must be closed or disclosed before any
  number derived from them goes in a paper. See §7.

---

## 6. What exists vs what must be built

| Paper asset | State |
|---|---|
| Standard specification | **Done** — `docs/00-locked-definition-v3.md`, `docs/01-standard.md` |
| Reference Benchmark, 5 interfaces | **Done** — Epics 1–6, 8 epics all closed |
| Load profile driver, ramp/hold/spike, clock-based pacer | **Done** — Epic 7 |
| Per-pod metrics, CPU requests, bounded Prometheus | **Done** — Stories 8.1–8.3 |
| Warm-up dial + startup CPU burn | **Done** — Stories 8.4, 8.11 |
| Scale-out delay recorder + `warmjudge` + HTML timeline | **Done** — Stories 8.5, 8.12 |
| 4-runtime calibration ports + measured presets | **Done** — Stories 8.6, 8.7; 48 runs, 16 citable |
| Autoscaler-owned guard, episode reset, trace replay | **Done** — Stories 8.8–8.10 |
| E1 scripted conformance run + results table | **To do** — ~0.5 day |
| **E4: HPA / KEDA / third scaler harness** | **To do — the long pole.** KEDA install, scaler configs, per-cell orchestration, metric extraction. ~2–3 days build |
| **E4: 27 runs** | **To do.** At ~20 min/run ≈ 9h machine time, parallelizable only by running overnight |
| SPEC-RG 8-principle audit | **To do** — ~0.5 day, mostly writing |
| Anonymized artifact | **To do** — ~0.5 day |
| 10-page ACM draft | **To do** — the writing itself, ~3 days |
| 3 open live-vs-replay divergences, 2 unpinned floors | **To do** — Epic 8 retro items 59, 62, 63 |

Also open and relevant: 18 retrospective action items, and a deferred-work ledger at 86
entries with 4 resolved. Items 62 and 63 (pin the served-load floors by value, state the
statistic each one sits on) are **paper-blocking** — an unpinned floor is a number we
cannot defend in review.

---

## 7. Two schedules

### Schedule A — ICPE 2027 research track (abstract today, paper 16 Nov)
Seven days. Only viable because E2, E3 and E5's evidence is already measured.

| Day | Work |
|---|---|
| Sun 9 Nov | **Register abstract** (title + ~200 words, no commitment). Decide Decision B. |
| Mon 10 Nov | Close retro items 62/63 (pin the floors). Stand up KEDA + HPA on the chart. E1 scripted run. |
| Tue 11 Nov | Build the E4 harness: per-cell orchestration, metric extraction, one pilot cell end to end. |
| Wed 12 Nov | **Go/no-go.** Pilot cell must show a measurable difference between `off` and `jvm-like`. If not, fall back to Emerging Research (1 Feb). Start the 27-run matrix overnight. |
| Thu 13 Nov | Matrix completes; analysis; figures. Draft §1–§4 in parallel. |
| Fri 14 Nov | Draft §5–§9. Anonymized artifact. |
| Sat 15 Nov | Full internal review pass (`bmad-review`), fix, trim to 10 pages. |
| Sun 16 Nov | Submit. |

Risk: Wednesday's go/no-go is real, not ceremonial. If the pilot cell shows no separation,
E4's hypothesis is unsupported and the paper has no case study — at which point the right
move is the 1 Feb Emerging Research track with E1–E3 and E5 only, which is an honest,
publishable *"here is a contract and the evidence it is implementable"* paper without the
autoscaler claim.

### Schedule B — ICPE 2027 Emerging Research track (1 Feb 2027)
Twelve weeks. Do E4 properly: more autoscalers, more repetitions, multi-node, possibly a
real cloud cluster; close the 18 open action items and sweep the 86-entry ledger first;
submit the full research paper to a mid-2027 venue instead and use Emerging Research as the
early-signal venue. Lower risk, loses a year of priority against ScalerEval and
ContinuumBench, both of which are already moving in this space.

**Recommendation: register the abstract today under Schedule A, and treat Wednesday 12 Nov
as a genuine decision point.** The abstract is free optionality; the Wednesday gate is what
keeps this honest.

---

## 8a. Revision — 2026-11-18

Schedule A was not executed: the 16 Nov deadline passed with the paper sprint stopped on
day one (the HPA chart work sat uncommitted; no commits anywhere between 31 Oct and 18 Nov).
Three decisions replace the corresponding ones below.

**Venue: CCGrid 2027**, Track 5 *Performance Modeling, Analysis, and Optimization*, which
names benchmarking explicitly. Abstract **24 Nov 2026**, paper **1 Dec 2026**, notification
1 Feb 2027, camera-ready 16 Mar 2027, conference 24–27 May 2027, Dallas–Fort Worth, with
in-person presentation required for inclusion in the proceedings. **10 pages including
references, figures and tables** (tighter than ICPE's 10 excluding), IEEE template,
double-blind. The anonymity obligations in `abstract.md` carry over unchanged.

**Decision B is revised from B1 to B3 — split.** Paper 1 is the benchmark as subject, with
autoscalers appearing only as a short discriminating probe (§6 of `OUTLINE.md`) and no
ranking claim; `docs/00-locked-definition-v3.md` still stays at v3. Paper 2 is the
autoscaler comparison proper — HPA on CPU, KEDA on a Prometheus request-rate trigger, and a
predictive/RL scaler — targeting ICPE Emerging Research (1 Feb 2027) or a full venue
mid-2027. B1's framing guard still governs every sentence of paper 1.

**E4 therefore moves out of paper 1.** The 27-run matrix, KEDA and the RL scaler are paper
2's work; §6 of the outline keeps only an HPA probe at `off` vs `jvm-like`. This is what
makes 1 Dec feasible at all: paper 1 rests on E1–E3 and E5, whose evidence is already
measured.

**Decision C is unchanged** — the delay-aware-autoscaler motivation stays out of both papers
unless paper 2 makes the scaler itself the contribution.

---

## 8b. Revision — 2026-12-25 — venue decided: journal first

CCGrid was not submitted either. The 1 Dec deadline passed in the same way 16 Nov did:
the evidence kept being measured (E1 conformance and the §6 probe both landed 14 Dec) while
no draft was written. **Two deadline-driven plans have now failed in the same manner**, and
that is the fact the venue choice is made against, not the venues' own merits.

### The decision

**Paper 1 → a Q1 journal. Primary: Future Generation Computer Systems** (Elsevier, Q1,
SJR 1.484, 4–8 week first decision). Named alternative: **Journal of Systems and Software**
(SJR 0.95, 8–11 weeks). Target submission **31 January 2027**, held after an inflated
estimate was corrected — see the scope revision at the end of this section and
`OUTLINE-JOURNAL.md`'s work plan.

**JSS was the original pick and was changed 2026-12-25** when the scope grew to include the
autoscaler comparison. JSS is a software-engineering journal and roughly three-fifths of the
paper is now cloud-systems measurement; FGCS is where that subject lives, rates higher,
decides faster, and is the most frequent venue in this project's own screening set (48
included studies), so its reviewers already know the area and the competing work. It also
lowers the paper's lead review risk, because single-cluster evaluation is ordinary in a
cloud venue and scrutinised harder in an SE one. Both are Q1, so either clears the stated
bar.

**Paper 2 → IC2E 2027**, 15th IEEE Int. Conf. on Cloud Engineering, Hannover, 28 Sep –
1 Oct 2027. Abstract **16 Apr 2027**, paper **23 Apr 2027**, notification 19 Jun (with a
shepherding phase), camera-ready 31 Jul. Verified against the conference's own CFP on
2026-12-25, not an aggregator.

### Why a journal, and why not January's conferences

Every January deadline fails at least one of the four stated criteria (fit, acceptance
rate, recognition, review time) once the requirement of a *full-paper, high-fit, CORE ≥ B*
venue is applied:

| Deadline | Venue | CORE | Fit | Disqualifier |
|---|---|---|---|---|
| 11 Jan | SIGMETRICS Winter | A* | Medium | Measurement/modelling depth; 17 days |
| 13 Jan | ICDCS | A | Medium | Fit; Melbourne |
| 18 Jan | HPDC | A | Medium | HPC audience, not cloud-benchmark |
| 19 Jan | ATC | A | **High** | A-rank, ~16–20%, no extensions, 25 days from zero draft |
| 31 Jan | ICPE Data Challenge | B | — | Must use ICPE's dataset, not ours |
| 31 Jan | COMPSAC | B | Medium | Broad scope → non-expert reviewers; Tokyo |
| 1 Feb | ICPE Emerging Research | B | Topic only | See below |

ICPE's Emerging Research track was the sheet's nominated fallback and does not survive
reading its own CFP: scope is "work-in-progress and new-ideas contributions … possibly with
limited or no evaluation", **benchmark and tool contributions are not named in scope** (ICPE
routes those to Posters & Demonstrations), the limit is **6 pages**, papers appear in the
*companion* proceedings, review is **double-anonymized**, and ICPE 2027 is 100% Open Access
with a **USD 500 / 750 APC** on every track.

Taking ATC on 19 Jan would repeat November exactly, against a harder venue.

The journal's decisive property is not prestige but **a target date that can slip without
losing the venue**. Secondary reasons: no page limit, so the Standard, the reference
implementation, the four-runtime portability result, E1 and the §6 probe fit in one paper
instead of being cut to ten inclusive pages; first-decision times (JSS ~8–11 weeks per
SciRev, FGCS 4–8 weeks per LetPub) that beat most of the table above; a revision round
rather than a binary reject, which matters for a first paper; and no APC on a hybrid
journal — **unverified**, see below.

### The duplicate-publication constraint this order creates

Conference → journal is the normal order. **Journal → conference is not**, and IC2E will
treat a shortened paper 1 as duplicate publication. Decision B3 already resolves this:
IC2E 2027 gets **paper 2** — the autoscaler comparison proper, HPA on CPU vs KEDA on a
Prometheus request-rate trigger vs a predictive/RL scaler, where a ranking claim is
permitted. Consequence: the 27-run matrix, KEDA and the RL scaler must be built between
February and April 2027. Decision C still governs unless paper 2 makes the scaler itself
the contribution.

### Framing revision, same day — problem-first, not standard-first

Achintha's decision: the paper does **not** present itself as "here is the Standard". It
presents measured problems in selecting a benchmark application for autoscaler evaluation, a
benchmark built to fix those specific problems, and the evidence it does. A change of **claim
type, not of content** — the five interfaces and the two-layer conformance model are
unchanged, and are presented as this benchmark's design rather than as a rule for others.

Stronger because it is an empirical claim rather than an authority claim (a standard proposed
by one author with one implementation invites *says who?*), because §1 is already a catalogue
of measured problems, because it makes the autoscaler comparison load-bearing rather than
decorative, and because it **dissolves the v3 tension** — the subject becomes benchmark
applications, which is what v3 §1 names.

The duty it creates: every problem in §1 must map to a fix with evidence, **and the unfixed
ones must say so**. Carried as **Table T0** in `OUTLINE-JOURNAL.md`, with two honest NOT
rows — latency fidelity (Story 10.1's histogram) and automated conformance checking (no
Evaluator). Gray and SPEC-RG are demoted from authority to method: they are how the
requirements were derived and audited, not the right to prescribe.

### Scope revision, same day — both contributions in one paper

Achintha's decision, after the venue was settled: **one journal paper carries both the
benchmark and the autoscaler comparison**, and **IC2E 2027 becomes DRAKE's paper** rather
than a re-cut of paper 1. This supersedes Decision B3's split and restores what the original
request asked for — "the CloudBench benchmark application, evaluated using existing
autoscaler results".

Three consequences, detailed in `OUTLINE-JOURNAL.md`:

1. **`docs/00-locked-definition-v3.md` stays at v3.** Its §1 sentence scopes the Standard
   and the Evaluator, not what research may do with the Reference Benchmark. The permission
   is conditional on the abstract saying "a Standard and a Reference Benchmark, and a
   comparison it makes possible" and never "a benchmark for evaluating autoscalers".
2. **Decision B1 is relaxed, not deleted.** §6.5 may compare HPA and KEDA; it must not
   *rank* them, because a ranking from one kind cluster is far more exposed to the external
   -validity threat than a "the benchmark reveals this" claim, and buys nothing.
   **Decision C is unchanged** and now has a home: DRAKE's motivation belongs to IC2E.
3. **31 January stands.** A first pass moved it to 13 February on a ~27-working-day
   estimate; that estimate costed 16 days of *writing* as human effort when the drafting is
   Claude's, and costed the cluster work at 2 days when a probe cell measures ~25 min
   wall-clock, so 6 KEDA cells is ~3 hours. The real long pole is teaching the probe
   analyser what "comparable" means when the **scaler** is the variable rather than the
   warm-up preset — a KEDA arm has no HPA settings of its own. DRAKE is **already built and
   trained**
   (`github_projects/kubepredict/` — DQN with LLM reward calculation, recorded training and
   eval runs, HPA baseline comparison), so IC2E is not gated on building a scaler, and its
   working KEDA setup can be lifted for §6.5's harness rather than rediscovered.

### What changes about the writing

`OUTLINE.md` is **budgeted to a limit that no longer applies** (10 pages inclusive, IEEE
two-column, double-blind). Three consequences:

1. **Anonymity work is off the critical path.** JSS is single-anonymous for authors in the
   usual Elsevier model (verify at submission). The anonymized artifact, the scrubbed
   Zenodo deposit and the third-person self-citation audit are no longer blocking. The
   system's own name may appear.
2. **§5 stops being the section that gets cut**, and §2's rubric — Gray's four criteria plus
   the SPEC-RG eight principles, fixed before the design — becomes a strength rather than a
   luxury. JSS is the venue that rewards it.
3. **Ecological validity becomes the lead review risk.** A journal reviewer has room to
   insist on more than one kind cluster on one machine, where a 9-page conference paper
   would have let the §8 limitation stand. Decide before drafting §5 whether to add a
   multi-node or real-cloud run, or to argue the contract is cluster-independent and the
   kind run is its existence proof. This is the single most likely cause of a major revision.

### Unverified, to check before submitting

- **JSS aims-and-scope, article types, length guidance and APC/hybrid status.**
  ScienceDirect returns HTTP 403 to automated fetches; these pages need opening in a
  browser. The JSS **"In Practice" track is not our route** — it is 4 pages, requires an
  industry first author, and excludes studies in artificial settings. We want the regular
  research article track.
- Whether the institution's department discounts any candidate publisher.
- `conference-targets-2027.xlsx` → **Passed** tab records ICPE 2027 research track as
  *"Submitted (per paper/PLAN.md)"*. **This is false** — §8a of this document says the
  deadline passed unused. Correct the cell, or a future plan will be built on it.

---

## 8. Decisions — settled 2026-11-09 (B superseded by §8a)

**Decision A: Schedule A.** Abstract registered today; full paper 16 Nov; **genuine go/no-go
on Wednesday 12 Nov** gated on the pilot cell showing separation between `off` and
`jvm-like`. Fallback on a no-go is the 1 Feb Emerging Research track with E1–E3 and E5 only.

**Decision B: B1 — autoscalers as instruments.** The benchmark is the subject throughout.
HPA and KEDA appear only as a probe demonstrating the benchmark discriminates. No claim
ranks one autoscaler against another; no repo document changes; `docs/00-locked-definition-v3.md`
stays at v3. If a draft sentence starts to read as an autoscaler comparison, it is wrong and
gets rewritten.

**Decision C: the project's delay-aware-autoscaler motivation stays out of this paper
entirely.** The introduction motivates from the published literature only — interface
heterogeneity, the instrumentation gaps, the service-count disagreements, and Dashtbani &
Tahvildari's lifecycle findings. That evidence is strong enough to carry §1 alone. The
standing repo-facing rule therefore extends to the paper; revisit only if a second paper is
written where the scaler itself is the contribution.

### Original framing options, kept for the record
`docs/00-locked-definition-v3.md` §1 states, in a document marked *Locked* and *source of
truth*: "It does not evaluate autoscalers or any other tool that uses a benchmark."
`docs/01-standard.md` §1 repeats it as explicit out-of-scope. A paper whose evaluation
section runs HPA and KEDA has to say which of these it is doing:

- **B1 — autoscalers as instruments (recommended).** The benchmark is the subject; the
  autoscalers are a probe demonstrating it discriminates. Fully consistent with the locked
  definition, and it is exactly what TeaStore does with its multi-tier autoscaling case
  study. No repo doc changes.
- **B2 — reframe CloudBench as an autoscaler-evaluation benchmark.** Stronger, more
  fashionable claim; collides directly with ScalerEval and ContinuumBench on their own
  ground; and contradicts a locked document, which would need a v4 rather than an edit.
- **B3 — split.** This paper is B1; the autoscaler comparison becomes a second paper once
  the delay-adjustable scaler exists.

Next action: `paper/abstract.md` holds the title, the paste-ready abstract, and the
double-anonymous naming caveat — the system's public name must not appear in the submission.
