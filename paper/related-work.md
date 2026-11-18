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

### TORAI — Pham, Ha, Zhang & Zhang `[FULL TEXT READ 2026-11-19]` ⭐ §1's primary source

**Not a preprint.** *TORAI: Multi-source Root Cause Analysis for Blind Spots in Microservice
Service Call Graph.* Luan Pham, Huong Ha, Xiuzhen Zhang (RMIT), Hongyu Zhang (Chongqing).
**Proc. ACM Softw. Eng. Vol. 3, No. FSE, Article FSE130 (July 2026), 23 pages.**
DOI 10.1145/3808137. arXiv:2604.13522v2. Cite the FSE version, not arXiv.

**§4.1 "Blind spots in the benchmark systems", p. 11 — quote this verbatim in §1:**

> "Despite their widespread use for benchmarking, these systems have several blind spots
> (i.e., services without traces) by default. In the Online Boutique system, 7 out of 11
> services are instrumented with tracing, leaving **4 blind spots**. The Sock Shop system is
> **not instrumented at all**, meaning no traces are available to construct a service call
> graph. In the Train Ticket system, 27 out of 64 services are instrumented with tracing,
> resulting in **37 blind spots**. Existing RCA methods that rely on call graphs will be
> unable to diagnose root causes in these blind spots, as they do not appear in the call
> graph."

So all three instrumentation figures come from one peer-reviewed source, and Train Ticket's
**64** services come from here too. Figure 1 draws the Online Boutique call graph with the
blind spots dashed — a usable figure to reference.

**More §1 material from §2.3.1, all attributed in-paper:**
- Systems can comprise **up to 1,500 services**.
- Shen et al.: engineers "spend hours to instrument mere tens of lines of code for a single
  component", so they lack time to instrument every component before deployment.
- TraceWeaver "explicitly acknowledges that eBPF is *insufficient to solve the tracing
  challenge*" because "there is no guarantee that the application will propagate these
  headers to related outgoing backend requests."
- Industry reports confirm blind spots "remain prevalent in production systems despite
  advances in eBPF-based tracing."

**Scope:** 270 failure cases across Online Boutique, Sock Shop and Train Ticket, plus 10
real-world incidents, against nine RCA baselines.

### Train Ticket `[VERIFIED 2026-11-19]`
Service counts genuinely disagree — but not with the figures this file first recorded.

- **64 services** — TORAI §4.1 (above), and the most common figure in the literature.
- **41 microservices** — an autoscaling paper, which also says the business logic alone is
  24 microservices across five layers. The count depends on what is included.
- **40 services** — a microservice-set survey.
- **68: RETRACTED.** No source for this figure was found. Use **41 vs 64**.

### Sock Shop / Online Boutique `[VERIFIED 2026-11-19]`

- **Online Boutique: 7 of 11 instrumented, 4 blind spots** — TORAI, verbatim above. ✅
- **Online Boutique: 12 services** — **BARO** (arXiv 2405.09330, Pham, Ha, Zhang) against
  TORAI's **11**. ✅ The two papers share two authors, which makes the disagreement sharper,
  not weaker: the same group counted the same application differently in two papers.
- **Sock Shop: 15 vs 11 services** — ✅ both figures exist. 15 in papers describing the
  Weaveworks application and in a 2026 RCA survey; 11 in BARO and elsewhere; 8 in a survey
  excluding databases and infrastructure. *Still to do: pin one exact citation per figure.*
- **Sock Shop: "not instrumented at all, no traces"** — ✅ **sourced to TORAI §4.1, verbatim,
  qualified "by default".** An earlier revision of this file retracted this claim as false on
  the strength of a search summary of **FastFI** (arXiv 2601.14800), which says Sock Shop and
  Train Ticket "employ OpenTracing" and that its authors migrated their tracing to
  OpenTelemetry. **That retraction was wrong.** Two peer-reviewed-or-preprint sources
  disagree about whether a benchmark application ships with tracing at all.

**How to use the disagreement — this is stronger than either claim alone.** Do not assert
flatly that Sock Shop has no tracing. Write that TORAI reports it uninstrumented *by
default* while FastFI reports it employing OpenTracing, and that nothing in either
application forces it to state which is true of the deployment under test. That is §1's
thesis in one example, and it is more defensible than quoting one side. **To do before
submission:** read FastFI's own wording at source rather than via a search summary, and
check whether it describes stock Sock Shop or a fork.

### µBench — Detti et al. `[ABSTRACT ONLY]`
"An Open-Source Factory of Benchmark Microservice Applications." A Kubernetes tool that
*generates* customized benchmark applications. Its motivation is the closest in the
literature to ours: fixed demo apps are good for realism and bad for sensitivity analysis.
**Use:** cite approvingly, then distinguish — µBench parameterizes *topology*, we fix the
*interface* and parameterize *startup dynamics*. They compose.
PDF: `netgroup.uniroma2.it/Andrea_Detti/papers/journals/Bench_an_open-source_factory_of_benchmark_microservice_applications.pdf`

---

## Shelf 2 — Autoscaler evaluation harnesses (the collision)

### ScalerEval — Xie, Wang, Luo, Yong, Tan, Li `[FULL TEXT READ 2026-11-19]` ⭐ §7's collision

*ScalerEval: Automated and Consistent Evaluation Testbed for Auto-scalers in Microservices.*
Shuaiyu Xie, Jian Wang†, Yang Luo, Yunqing Yong, Yuzhen Tan, Bing Li† — School of Computer
Science, Wuhan University, and Zhongguancun Laboratory. arXiv:2504.08308v1, 11 Apr 2025,
**4 pages**. Code: `github.com/WHU-AISE/ScalerEval`.

**Same lab as FastFI** (Tan, Wang, Xie, Li, Yong overlap), which is the other side of our §1
Sock Shop disagreement. Worth knowing when citing both.

**What it is.** A one-click testbed automating the five stages of auto-scaling evaluation:
benchmark initialization, scaler registration, workload injection, metric collection,
performance assessment. Scalers plug in through a template of three functions — `register`,
`cancel`, `scale(ms, replica_num)` — over MAPE-K, with shared Monitor (Prometheus) and
Executor (Kubernetes API) implementations provided.

**⚠ Their challenge 3 is our thesis, stated by them, one year earlier.** Quote it in §7:

> "Inconsistent benchmark across evaluations. The runtime state of microservices is in
> constant flux because of some changes occurring in environment, cache, or persistent
> storage. This unstable run-time behavior furnishes inconsistent benchmarks for each
> evaluation process, **resulting in unfairness across different auto-scalers.** To mitigate
> the inconsistency problem, the selected benchmark and the corresponding infrastructure
> should be reset before auto-scaling experiments."

So the benchmark-side problem is **already recognised as first-class** by the closest
competing work. Do not present it as unnoticed. The paper is stronger for conceding this,
and the distinction that survives is sharper than the one `PLAN.md` currently draws:

- **Their fix is a reset.** ScalerEval "proactively resets microservice-based systems and
  monitoring infrastructure before each test." That makes the application a *repeatable
  constant* — consistency across runs.
- **A reset is necessary and not sufficient.** It is external and blind: nothing in it asks
  the application whether it has reached a state worth measuring from. A benchmark reset to
  "all pods Ready" is not reset to a comparable state if those pods cannot yet carry load —
  which is precisely the Ready-to-warmed gap, and precisely what Dashtbani & Tahvildari
  observed costing KHPA false scale-outs. **Our CAP-4 resets to a *measured warm* baseline;
  theirs resets to a restarted one.**
- **Consistency is not the same as declarability.** Even a perfectly repeatable application
  cannot tell a study what its startup dynamics are, nor let the study vary them. Their
  design makes benchmark applications interchangeable constants; ours makes them
  self-describing and parameterisable. E4 is the experiment showing the difference matters.

**Their evaluation, for the rigour comparison in §7:** three auto-scalers from academia and
industry — PBScaler, Showar, and KHPA at 20/50/80% CPU thresholds — plus a `NoneScaler`
control, on **Online Boutique and Sock Shop**, taken as given. 20 minutes of workload derived
from the Wiki-Pageviews trace of 16 March 2015, capped at 740 concurrent users. One master
and one worker node, 32 CPU cores, 96 GB RAM. SLA 500 ms. Table II reports SLA violation
rate, success rate, CPU and memory. All scalers cut SVR by at least 0.85 against NoneScaler.

**Weaknesses to note without sneering** — they are explicit that these are "preliminary
experiments":
- 4 pages, no related-work comparison section, one 20-minute trace, one cluster.
- Horizontal only; vertical scaler support is stated future work.
- The two benchmark applications are exactly the two TORAI reports as having 4 blind spots
  and no tracing at all respectively. ScalerEval sidesteps this by collecting only
  Prometheus node- and service-level metrics rather than traces — so blind spots do not bite
  them directly, but the topology opacity our §1 describes still does.

**How to phrase the positioning.** ScalerEval standardises the *consumer* side and resets the
application to make it consistent; we specify the *application* side so it can describe and
vary itself. The two compose: a ScalerEval-style harness driving contract-conformant
applications is strictly better than either alone. Say that — it is true, it is generous, and
it is a much better look than claiming they missed something they explicitly listed as
challenge 3.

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
