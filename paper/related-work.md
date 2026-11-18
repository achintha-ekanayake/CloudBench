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

### Train Ticket `[SECONDARY]`
A larger testbed built for replicating industrial faults. **Reported with 41 services in one
source and 68 in another** — itself evidence for our §1 argument that these apps are not
self-describing.

### Sock Shop / Online Boutique `[SECONDARY]`
The two most-used apps in autoscaler studies and the source of our best motivating evidence:
- Online Boutique: **7 of 11 services instrumented with tracing, 4 blind spots.**
- Sock Shop: **not instrumented at all** — no traces, so no service call graph.
- Service counts disagree across papers: Sock Shop 15 vs 11; Online Boutique 12 vs 11.
**Use:** §1's empirical core. **To do:** these came from search summaries of RCA papers
(BARO arXiv 2405.09330, TORAI arXiv 2604.13522, and a fault-injection paper). Trace each
claim to the paper that makes it and cite *that* paper, not the summary.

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

### Key Considerations for Auto-Scaling: Lessons from Benchmark Microservices — Dashtbani & Tahvildari; arXiv:2510.02585, 2 Oct 2025 `[ABSTRACT ONLY]`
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
