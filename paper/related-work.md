# Annotated Bibliography — CloudBench paper

Gathered 2026-11-09. **Verification status is marked per entry.** Entries marked
`[ABSTRACT ONLY]` or `[SECONDARY]` have not been read in full — do not cite a specific
number or claim from those until the primary PDF is read. Several figures below came from
search summaries and aggregator pages and are flagged accordingly.

---

## Shelf 1 — Benchmark applications (we are not one of these)

### DeathStarBench — Gan et al., ASPLOS 2019 `[SECONDARY]`
"An Open-Source Benchmark Suite for Microservices and Their Hardware-Software Implications
for Cloud & Edge Systems." The field's default suite. Applications span social networking,
media streaming, e-commerce, banking and IoT control, with containerized microservices and
realistic service graphs; positioned as representative of large end-to-end services,
modular and extensible.
**Use:** the baseline citation for "benchmark suites exist." **Caution:** an aggregator page
(emergentmind) reports specific latency figures that could not be verified against the
original — read the ASPLOS PDF before quoting any number.

### TeaStore — von Kistowski, Eismann, Schmitt, Bauer, Grohmann, Kounev; MASCOTS 2018, pp. 223–236 `[SECONDARY]`
"A Micro-Service Reference Application for Benchmarking, Modeling and Resource Management
Research." Five services plus a registry (WebUI, Auth, Recommender, ImageProvider,
Persistence), each deliberately given *distinct performance traits* — Auth does password
hashing, Persistence wraps the DB. Positioned for performance-model extraction, **multi-tier
autoscaler testing**, and energy/power prediction.
**Use: this is the structural template for our paper.** It is a reference application paper
whose utility section includes autoscaling — i.e. prior art for Decision B1, using
autoscalers as a demonstration rather than a subject. Also the precedent for justifying
services by behavioural distinguishability rather than realism, which is the argument our
four-runtime port makes.
**To do:** get the MASCOTS PDF; the section layout and the actual case studies could not be
confirmed from search. A 2020 Springer chapter (doi 10.1007/978-3-030-41705-5_14) is a
follow-up with an energy-efficiency case, not the original.

### Train Ticket `[VERIFIED 2026-11-19]`
A larger testbed built for replicating industrial faults. Service counts genuinely disagree,
but **not with the figures previously recorded here.**

- **64 services** — the most common figure in the literature.
- **41 microservices** — an autoscaling paper, which also says the business logic alone is
  24 microservices across five layers. So the count depends on what is included.
- **40 services** — a microservice-set survey.
- **68: RETRACTED.** No source for this figure was found. The earlier "41 and 68" claim in
  this file and in `PLAN.md` §1 was wrong. Use **41 vs 64**, and cite both papers directly.

### Sock Shop / Online Boutique `[PARTLY VERIFIED 2026-11-19]`
The two most-used apps in autoscaler studies, and the intended empirical core of §1. Each
claim traced to the paper that makes it:

- **Online Boutique: 7 of 11 services instrumented with tracing, 4 blind spots** — this is
  **TORAI** (arXiv 2604.13522, Luan Pham, Huong Ha, Xiuzhen Zhang, Hongyu Zhang), which also
  describes Online Boutique as 11 services. ✅ Attributed. *Still to do: quote the exact
  sentence from the PDF body — the arXiv PDF did not yield extractable text, so the
  attribution currently rests on a search summary of it, not on our own reading.*
- **Online Boutique: 12 services** — **BARO** (arXiv 2405.09330, Luan Pham, Huong Ha,
  Hongyu Zhang). ✅ So the 12-vs-11 disagreement is BARO vs TORAI, and both are citable.
  Note they share two authors, which makes the disagreement *more* telling, not less: the
  same group counted the same application differently in two papers.
- **Sock Shop: 15 vs 11 services** — ✅ both figures exist. 15 appears in papers describing
  the Weaveworks application and in a 2026 RCA survey; 11 appears in BARO and elsewhere. A
  survey that excludes databases and infrastructure gives 8. *Still to do: pin one exact
  citation per figure.*
- **Sock Shop: "not instrumented at all, no traces" — RETRACTED. This claim is false.**
  **FastFI** (arXiv 2601.14800) states that Sock Shop and Train Ticket communicate over
  RESTful HTTP and employ OpenTracing, and that its authors migrated the distributed tracing
  in Sock Shop, Hotel Reservation and Train Ticket to OpenTelemetry. Sock Shop has tracing.
  **Do not put this claim in the paper.** A reviewer who uses Sock Shop would catch it
  immediately, and it was load-bearing for §1 as previously drafted.

**What survives for §1.** The instrumentation argument now rests on TORAI's blind-spot
finding for Online Boutique (4 of 11 services untraced *as deployed in that study*) rather
than on any application lacking tracing outright. That is a weaker but true claim, and it
makes the sharper point anyway: coverage is a property of how a study deployed the
application, which is exactly what nothing forces the application to declare. FastFI and
TORAI disagreeing about Online Boutique's tracing is itself usable evidence.

### µBench — Detti et al. `[ABSTRACT ONLY]`
"An Open-Source Factory of Benchmark Microservice Applications." A Kubernetes tool that
*generates* customized benchmark applications. Its motivation is the closest in the
literature to ours: fixed demo apps are good for realism and bad for sensitivity analysis.
**Use:** cite approvingly, then distinguish — µBench parameterizes *topology*, we fix the
*interface* and parameterize *startup dynamics*. They compose.
PDF: `netgroup.uniroma2.it/Andrea_Detti/papers/journals/Bench_an_open-source_factory_of_benchmark_microservice_applications.pdf`

---

## Shelf 2 — Autoscaler evaluation harnesses (the collision)

### ScalerEval — Xie, Wang, Luo, Yong, Tan, Li; arXiv:2504.08308, 11 Apr 2025, 4 pages `[ABSTRACT ONLY]`
**The single most important entry here — it is our mirror image.** An "end-to-end automated
and consistent testbed for auto-scalers in microservices." Argues that evaluating
autoscalers is slow and manual: researchers must implement many fundamental interfaces,
perform complex manual steps, and bring deep domain knowledge, and that human intervention
introduces operational errors making results inconsistent across autoscalers. Provides core
interfaces *for implementing autoscalers* plus one-click evaluation orchestration. Public
GitHub. Reported (via search) to compare approaches on Online Boutique and Sock Shop
including KHPA variants at 20/50/80% CPU thresholds; no KEDA.

**Why it matters to us.** ScalerEval diagnoses *exactly our problem* — interface
heterogeneity causing inconsistent results — and solves it on the opposite side of the
boundary. It standardizes the autoscaler and treats the benchmark app as a given,
interchangeable substrate. Our E4 is the experiment that tests that assumption, and we
expect it to fail: swap the app's startup delay and the ranking moves. Confronting this
head-on in related work is non-negotiable; a reviewer who knows ScalerEval and does not see
it cited will reject.
**Opportunities:** 4 pages, preprint, no peer-reviewed venue listed, and no related-work
comparison section — room for a fuller treatment.
**To do, high priority:** read the PDF and the GitHub repo. Confirm which apps and scalers,
and whether its "fundamental interfaces" overlap our five.

### ContinuumBench — arXiv:2609.08946 `[ABSTRACT ONLY]`
"Benchmarking Joint Autoscaling and Placement Across Evaluation Regimes in the Cloud-Edge
Continuum." Nine controllers including deployed HPA and KEDA policies, multiple seeds,
plus a MILP controller that bounds the headroom attributable to placement alone.
**Use:** the rigour bar. Multi-seed, multi-regime, with an optimality bound — this is the
methodological standard our E4 is measured against, and our 3 repetitions per cell look thin
beside it. Distinguish on scope: joint autoscaling *and placement* in a cloud-edge
continuum, not a benchmark-application contract.

### NimbusGuard — arXiv:2604.11017 `[ABSTRACT ONLY]`
Proactive Kubernetes autoscaling with Deep Q-Networks. Runs HPA, KEDA and a DQN scaler under
the same load pattern; reports the DQN taking 8 scaling events against 4 each for HPA and
KEDA, with HPA and KEDA more stable and resource-efficient but less responsive to sudden
spikes. **Single-run comparison, smaller scope.**
**Use:** evidence that the three-way comparison is being attempted *without* a
benchmark-side contract, and that single-run results are the current norm. Our repetitions
and identical replayed load profile are the answer. Also the closest thing to a published
HPA-vs-KEDA-vs-learned baseline, so useful for choosing E4's third scaler.

### Key Considerations for Auto-Scaling: Lessons from Benchmark Microservices — Majid Dashtbani & Ladan Tahvildari; arXiv:2510.02585, 2 Oct 2025 `[FULL TEXT READ 2026-11-19]`

**Read this entry before drafting §1 or §5.3. This paper is both our strongest motivating
citation and the closest prior art to our headline measurable.**

Six *named* autoscalers on Sock-Shop's `/login` chain (Front-end, User, Carts): **KHPA**
(Kubernetes' default, static CPU thresholds), **HEAT** (thresholds + linear regression),
**SHOWAR** (PID), **Fixed-PID** (PID with an offline-trained neural model for gains),
**MicroScaler** (Bayesian optimization), **PBScaler** (call-graph bottleneck detection with
genetic search). Not "several state-of-the-art methods" vaguely, as this file previously
recorded — six, by name, which makes it a far better citation.

Concrete findings we can quote:

- Carts (Java Spring) **required nearly five minutes to initialize** under default
  Kubernetes settings.
- JVM startup CPU spikes made **KHPA at a 50% CPU threshold scale out "even when no external
  workload was present"**, and the new replicas did the same — a runaway loop.
- Carts **exposed no health metrics by default**; they changed its Java options to enable a
  health endpoint.
- A readiness probe was added so the pod reports ready **only after the JVM was fully
  initialized**, "which kept KHPA from counting pods that couldn't yet serve traffic". A
  liveness probe with a startup delay stopped restarts during slow boots. In Train Ticket,
  aggressive probe timeouts caused repeated restarts on modest clusters.
- Table V (10-hour WorldCup98 trace, 150 ms SLO) — SLO violations / CPU core-minutes:
  KHPA 1,563 / 11,754 · HEAT 134,754 / 34,288 · SHOWAR 450,052 / 9,966 ·
  Fixed-PID 98,320 / 10,630 · MicroScaler 67,423 / 23,668 · PBScaler 387 / 6,928.

**⚠ Prior-art collision — handle explicitly in §1 and §5.3.** This paper already observes
that pods report Ready before they can serve load, and already identifies JVM warm-up as the
main source of false scale-outs. **We cannot claim nobody has noticed Ready ≠ able.** The
honest distinction, which is still a real contribution:

- They **hit it as an obstacle** in one application and **mitigated it** with readiness and
  liveness probes — and say so themselves, noting probes suppress the autoscaler's reaction
  without addressing the underlying provisioning problem.
- We make it a **declared, variable, measured contract property**: the application states its
  startup dynamics, a dial varies them across four runtime classes, and the gap is measured
  (26.2 s / 215.6 s / 377.1 s) rather than patched over.

Phrase §1 as "this has been observed as an engineering obstacle; no contract makes it
declarable or comparable", and cite them for the observation. Overclaiming novelty here is
the single easiest way to lose a reviewer who knows this paper.
**Our closest intellectual ally and the paper that most needs the gap we fill.** Applies
threshold-based, control-theoretic, learning-based, black-box-optimization and
dependency-aware autoscalers to Sock Shop with a WorldCup98-derived workload, and groups the
problems it finds by lifecycle stage: **Architecture** (service decomposition,
inter-service dependencies), **Implementation** (initialization overhead, metrics
instrumentation, error propagation), **Deployment** (resource limits, health checks).
Concludes that overlooking lifecycle concerns degrades autoscaler performance and that
lifecycle-aware engineering is needed.
**Use:** this is independent confirmation that *application-side* properties — the exact set
our Standard makes declared and controllable — dominate autoscaler outcomes. They
diagnose; we propose the contract. Cite as motivation, not as competition.
**To do:** read the PDF for its workload and metric definitions — good candidates to reuse
in E4 for comparability.

### Smart HPA — arXiv:2403.07909; Daedalus — arXiv:2403.02093; AAPA — arXiv:2507.05653; ADAPT — arXiv:2605.15788; BASE — arXiv:2402.12962 `[UNREAD]`
A pool of recent autoscalers. **Purpose: candidate for E4's third scaler.** Pick on
reproducibility — a public repo that installs on kind without a bespoke cluster — not on
novelty.

---

## Shelf 3 — Methodology and requirements

### Jim Gray (ed.), *The Benchmark Handbook*, 1993 — the four criteria `[SECONDARY]`
A domain-specific benchmark must satisfy **relevance** (measure performance on typical
operations in the problem domain), **portability**, **simplicity** (it must be understandable
or it will not be credible; feasible without excessive resources), and **scalability** (apply
to small and large systems, and scale as architectures evolve). Secondary analyses note the
criteria conflict: the size and complexity of a relevant workload fights feasibility and
portability.
**Use: the stated rubric for the paper's §2 requirements section.** This is the move that
makes our design answerable to something external rather than self-justifying. The
conflict point is also our honest defence on simplicity — five interfaces is a deliberate
trade against relevance.
**To do:** the 1993 handbook is awkward to source (a Scribd copy surfaced; Berkeley's
*Readings in Database Systems* summarizes it and links Gray's own web copy). Get a citable
version — ideally quote Gray directly rather than a summarizer.

### Papadopoulos, Versluis, Iosup et al., "Methodological Principles for Reproducible Performance Evaluation in Cloud Computing," IEEE TSE 2019, doi 10.1109/TSE.2019.2927908 `[SECONDARY]`
**Eight methodological principles** for measuring and reporting cloud performance, from a
joint effort coordinated by SPEC's Cloud Research Working Group; also presented as ICSE 2020
Journal First. A systematic review of top cloud venues 2012–2017 found **few published
studies follow the eight principles.** Focused on technical reproducibility. Also applies
the principles to the SPEC Cloud IaaS benchmark.
**Use: E5's rubric, and a differentiator.** Auditing ourselves against these *in the paper*
is cheap and rare. Being SPEC-endorsed makes it especially apt for an ICPE/SPEC submission.
Open-access technical report (easiest to work from):
`research.spec.org/fileadmin/user_upload/documents/rg_cloud/endorsed_publications/SPEC_RG_2019_Methodological_Principles_for_Reproducible_Performance_Evaluation_in_Cloud_Computing.pdf`
**To do:** get the eight principles verbatim. The term "checklist" could not be confirmed
and should not be used.

### "Benchmark Requirements for Microservices Architecture Research" `[UNREAD]`
Closest prior work at the *requirements* level rather than the artifact level — i.e. the
nearest thing to a predecessor for our Standard. **Must be read before claiming novelty for
the requirements framing.** (ResearchGate 314114327.)

### "Benchmarking Microservice Performance: A Pattern-based Approach" `[SECONDARY]`
Source of the paper's best single motivating sentence: benchmarking microservice
applications is hard because **each application requires its own custom benchmark and
benchmark implementation due to interface heterogeneity.**
**Use:** §1's opening. **To do:** verify the wording against the PDF — it is load-bearing
and currently comes from a search summary. (ResearchGate 340268330.)

### RCAEval — arXiv:2412.17015 `[UNREAD]`
"A Benchmark for Root Cause Analysis of Microservice Systems with Telemetry Data."
**Use:** a sibling pattern worth one sentence — a benchmark defined by the *telemetry
contract it guarantees* to a research activity, rather than by the application it ships.
Independent evidence that contract-first benchmarking is a live idea in adjacent subfields.

### Surveys for context `[ABSTRACT ONLY]`
- "Predictive Autoscaling in Cloud-Native and Federated Cloud-Edge Computing Environments:
  A Taxonomy and Future Directions," arXiv:2606.07046 — reactive/proactive/hybrid taxonomy.
- Xu (2025), "Auto-scaling approaches for cloud-native applications: a survey and taxonomy."
- "A Survey of Autoscaling in Kubernetes" (2022) — older but the standard survey citation.
- A 2026 ML-focused review (prereview.org, doi-10.20944-preprints202606.1094.v1) grouping
  ML autoscaling into supervised / unsupervised / RL / semi-supervised.
**Caution:** a claim that "a 2025 survey of 47 autoscaling systems found proactive
approaches consistently outperform reactive baselines on predictable workloads" appears
only in a *secondary* arXiv paper and could not be traced to an original. Do not cite it.

---

## Reading queue, in priority order

1. **ScalerEval** PDF + repo — the positioning depends on it.
2. **Dashtbani & Tahvildari** (2510.02585) — motivation and reusable metrics.
3. **TeaStore** MASCOTS PDF — the structural template and the autoscaling case-study precedent.
4. **Papadopoulos et al.** SPEC-RG report — the eight principles verbatim, for E5.
5. **Gray**'s four criteria in a citable form — for §2.
6. **Benchmark Requirements for Microservices Architecture Research** — novelty check.
7. **ContinuumBench** — the rigour bar for E4.
8. **DeathStarBench** ASPLOS PDF — baseline citation.
9. The scaler pool, filtered by whether it installs on kind — E4's third scaler.

## Gaps in the search so far

- No paper found that benchmarks DeathStarBench/TeaStore/Train Ticket together *with a
  stated design methodology* — possibly a genuine gap, possibly a search miss.
- No dedicated peer-reviewed HPA-vs-KEDA head-to-head. ContinuumBench and NimbusGuard are
  the closest. Worth a direct Google Scholar / arXiv listing search rather than web search.
- Nothing found on **Middleware or SoCC 2026/27** benchmark or artifact policies — unchecked
  as alternate venues.
- No prior work found that measures a **Ready-to-warmed gap** as a benchmark-side
  property. If that holds up under a proper search, it is the paper's novelty claim and
  deserves a dedicated search pass (terms: pod readiness vs capacity, warm-up latency,
  cold-start microservices Kubernetes, JVM warm-up autoscaling).
