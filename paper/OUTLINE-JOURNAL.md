# Paper 1 — journal structure design (FGCS)

**Status:** design, 2026-12-25. **Supersedes `OUTLINE.md`**, whose per-section budget was
built to CCGrid's 10-pages-inclusive limit and whose anonymity obligations no longer apply.
`OUTLINE.md` is kept for its per-section claim/evidence analysis, which carries over; its
page numbers do not.

**Target: Future Generation Computer Systems** (Elsevier, Q1, SJR 1.484), regular research
article. Alternative: Journal of Systems and Software. Self-set submission target
**31 January 2027**. Venue reasoning: `PLAN.md` §8b.

**Format:** single-column Elsevier (`elsarticle`), no hard page limit. Budget below is in
**words**, to roughly 12,300 excluding references. The binding constraint is no longer
space; it is **evidence per claim**.

---

## Framing — decided 2026-12-25, and it governs every section

**The paper is problem-first, not standard-first.** Achintha's decision, and the right one.

- **Do not write:** "This is the Standard that Kubernetes benchmark applications must
  satisfy." A prescriptive claim from one author with one implementation invites *says who?*,
  and no amount of evidence answers that question.
- **Write instead:** "Here is what measurably goes wrong when you pick a benchmark
  application to evaluate an autoscaler. Here is a benchmark built to fix those specific
  things. Here is the evidence it does."

This is a change of **claim type, not of content**. The five fixed interfaces and the
two-layer conformance model stay exactly as they are; they are presented as *the design of
this benchmark and why it is built that way*, not as a rule others must follow. The word
"standard" should be rare and lowercase in the paper, whatever the repository calls the
deliverable.

**Four reasons it is stronger:**

1. **It is an empirical claim, not an authority claim.** Defensible with evidence rather
   than with standing.
2. **It matches the evidence already in hand.** §1 is *already* a catalogue of measured
   problems — partial and undeclared instrumentation, papers disagreeing on service counts,
   two papers disagreeing on whether Sock Shop has tracing at all, lifecycle properties
   corrupting autoscaler results. Nothing new has to be found.
3. **It makes §6.5 load-bearing.** The problems are problems *for someone choosing a
   benchmark to evaluate an autoscaler*, so running autoscalers on the fix is the natural
   validation rather than a bolt-on.
4. **It removes the v3 tension entirely.** The subject is "benchmark applications used for
   autoscaler evaluation", which is precisely what `docs/00-locked-definition-v3.md` §1
   says this project is about. The earlier framing condition is no longer a tightrope.

**What it costs, and the one duty it creates.** "I fixed the issues" invites *did you?* —
so every problem named in §1 must map to a specific fix, with evidence, **and the ones not
fixed must say so.** Carry this as **Table T0**, early, with an honest status column:

| Problem (§1) | Fix | Evidence | Status |
|---|---|---|---|
| Instrumentation partial and undeclared | Metadata + Metrics as required interfaces | T1, §6.1 | addressed |
| Papers disagree on topology | declared service list + dependency topology | T1 | addressed |
| Offered vs served load conflated | four separate counters, never forced equal | §6.3(b) | addressed |
| Per-replica metrics under-read | per-pod scrape | §6.3(a) | addressed |
| Ready != able to serve | warm-up dial + `warmjudge` + the gap measure | §6.2, §6.4 | addressed |
| Startup dynamics not declarable or variable | warm-up presets | §6.2, §6.5 | addressed |
| Latency not trustworthy at low values | — | §8 | **NOT fixed** (Story 10.1 histogram) |
| Conformance not automatically checkable | — | §8, §9 | **NOT delivered** (no Evaluator) |

A table with two honest "not fixed" rows is worth more to a reviewer than eight green ticks,
and it is the same convention the project already uses — UNPROVEN is not a pass.

**Keep the generality claim, just demote it.** Do not claim authority; *do* claim the
contract is implementable by anyone, and point at four independent runtimes (§6.2) as the
evidence. That is a measured claim, not a prescriptive one.

---

## What changes from the conference design

| | CCGrid design | JSS design |
|---|---|---|
| Limit | 10 pp inclusive | ~11,000 words, references free |
| Anonymity | double-blind; name banned | single-anonymous; **the system's own name may be used** |
| Related work | §7, compressed to 0.75 pp | **§2, full treatment** — journals read RW early |
| Research questions | implicit | **explicit and numbered** — journals expect them |
| Threats to validity | folded into §8 "Limitations" | **its own section**, by validity class |
| Section that gets cut | §5 (the contribution) | nothing; §5 expands |
| Lead review risk | page limit | **ecological validity** (one kind cluster, one machine) |

---

## Scope: both contributions in one paper — decided 2026-12-25

**Achintha's decision, replacing Decision B3's split.** One journal paper carries *both*
the benchmark and the autoscaler comparison. **IC2E 2027 becomes DRAKE's paper**, the
delay-aware RL autoscaler, not a re-cut of this one.

### Why this does not need a locked-document change

`docs/00-locked-definition-v3.md` §1: *"It does not evaluate autoscalers or any other tool
that uses a benchmark."* That sentence scopes **the Standard and the Evaluator** — the
Evaluator checks benchmark *applications* for conformance. It does not forbid a study in
which the authors compare autoscalers *using* the Reference Benchmark, which is the
benchmark being consumed for its stated purpose. **v3 stands; no v4.**

**The problem-first framing settles this on its own.** With the paper's subject stated as
"what goes wrong when a benchmark application is selected to evaluate an autoscaler, and a
benchmark built to fix it", the thing under study *is* benchmark applications — exactly what
v3 §1 names. The earlier tightrope ("say *a Standard and a comparison it enables*, never *a
benchmark for evaluating autoscalers*") is no longer needed as a guard, because the framing
does not go near the forbidden claim.

One residual rule still worth keeping: **the benchmark is the subject, the autoscalers are
the evidence.** If a sentence in the abstract or §1 makes an autoscaler the thing being
studied, rewrite it.

### What this replaces

Decision B1's framing guard ("autoscalers are instruments, never subjects, no ranking
claim") is **relaxed, not deleted**. §6.5 may compare, but §6.5 must not *rank* — see its
entry for why that costs nothing and buys external validity. Decision B3's two-paper split
is superseded: the autoscaler comparison comes home to paper 1.

**Decision C is unchanged and now has a proper home.** The delay-aware motivation stays out
of this paper entirely; it belongs to the IC2E DRAKE paper, where the scaler itself is the
contribution. Keeping it out also protects this paper's generality claim — a benchmark that
reads as special pleading for one tool is a weaker benchmark.

### The relationship to the IC2E paper

| | This journal paper | IC2E 2027 (23 Apr) |
|---|---|---|
| Subject | the Standard + Reference Benchmark | **DRAKE** |
| Autoscalers | HPA, KEDA — existing, published | DRAKE vs HPA, KEDA as baselines |
| Claim | the contract reveals what they do | the scaler is better, and why |
| Motivation | published literature only (Decision C) | delay-awareness, stated openly |

No duplicate-publication risk: different contributions, and IC2E cites this paper for the
benchmark *and* the baselines. **The harness is shared** — the KEDA work below is also
DRAKE's evaluation harness, so none of it is spent twice.

**DRAKE's state, for planning: built and trained** — `github_projects/kubepredict/`, a DQN
autoscaler with LLM reward calculation and validation, with recorded training and evaluation
load-test runs, reward-function iterations through v13, and an HPA baseline target for
HPA-vs-DQN comparison. (`github_projects/DRAKE/` and `lit-review/drake arcitecture/` hold
only documentation — do not read either as the implementation's state.) So the IC2E target
is not gated on building a scaler.

Two consequences for *this* paper:

1. **KEDA is already proven in that project** — `kubepredict`'s Makefile manages
   `ScaledObject`s and its adapter knows KEDA creates the HPA. The trigger configuration and
   the operational pattern can be lifted rather than discovered, so the harness estimate
   below drops from 3 days to ~2.
2. **Its evaluation to date is on TeaStore, not this benchmark**, and on minikube rather
   than kind. Re-evaluating DRAKE against the Reference Benchmark is the natural IC2E
   contribution and is exactly the arc the two papers describe: this paper builds the
   instrument, IC2E uses it. The HPA/KEDA cells measured here become IC2E's baselines.

---

## Research questions

State these at the end of §1 and answer them by number in §7. Journals mark a paper down for
an evaluation that does not say what it was asking.

- **RQ1.** What goes wrong, measurably, when a benchmark application is selected to evaluate
  an autoscaler — and can a benchmark application be built that fixes those specific things
  while leaving its internals free?
- **RQ2.** Is the contract implementable across independently written runtimes, and does
  conformance to it survive a change of language and framework?
- **RQ3.** What does the contract make measurable that a conventional benchmark application
  reports wrongly or not at all?
- **RQ4.** Does a declared application property that the contract exposes — startup
  dynamics — measurably change the behaviour of a consumer of the benchmark?
- **RQ5.** What does the contract reveal about how existing autoscalers behave, that a
  benchmark application without it could not have shown?

RQ1 is answered by construction (§4), RQ2 by the four-runtime port (§6.2), RQ3 by the three
fidelity results (§6.3), RQ4 by the warm-up probe (§6.4), RQ5 by the autoscaler comparison
(§6.5).

**RQ5 is new as of 2026-12-25 and it changes the paper's shape** — see "Scope: both
contributions in one paper" below. It does not change RQ1–RQ4.

---

## Section outline

### §1 Introduction — ~1,200 words
**Claim:** benchmark applications are measured constantly and specified never, and that gap
blocks a named research activity.
**Evidence (all published, none ours):** interface heterogeneity — each application needs its
own custom benchmark implementation; instrumentation is partial per-app (TORAI, FSE 2026:
Online Boutique 7 of 11 services traced, Sock Shop not instrumented at all, Train Ticket 27
of 64); papers disagree on what the applications even are (Sock Shop 15 vs 11 services,
Online Boutique 12 vs 11 by two papers sharing two authors, Train Ticket 41 vs 64); and
FastFI vs TORAI **disagree on whether Sock Shop has tracing at all** — present the
disagreement, it is the section's thesis in one example.
**Close with:** the four RQs and a contributions list.
**Guard:** the delay-aware-autoscaler motivation stays out entirely (Decision C).

### §2 Related work — ~1,600 words — *moved up and expanded*
Three shelves, per `related-work.md`. At journal length this stops being a list and becomes
a positioning argument.
1. **Benchmark applications** — DeathStarBench, TeaStore, Train Ticket, Sock Shop, Online
   Boutique, uSuite. *We are the contract they would each satisfy, not a seventh demo app.*
   Say this explicitly or reviewers will read us as one.
2. **Autoscaler evaluation harnesses — the real collision.** **ScalerEval** (arXiv
   2504.08308) standardizes the *autoscaler* side and takes the application as given. Their
   challenge 3 **already names benchmark-side inconsistency** as a source of unfairness.
   Concede it, then draw the line where it falls: their fix is to *reset* the application to
   a repeatable state; a reset is blind to whether restarted pods can yet carry load, and a
   repeatable application still cannot *declare or vary* its startup dynamics. The two
   compose. **ContinuumBench** (arXiv 2609.08946) — the rigour bar, distinguish on scope.
   **NimbusGuard** (arXiv 2604.11017) — single-run, which repetitions answer.
3. **The lifecycle finding we build on, and must not overclaim past.** Dashtbani &
   Tahvildari (arXiv 2510.02585) apply six named autoscalers to Sock Shop's `/login` chain
   and find application-side lifecycle properties degrade autoscaler performance; carts took
   ~5 min to initialize; JVM startup CPU made KHPA scale out with no external workload.
   **They already observe that pods report Ready before they can serve load** and mitigate
   it with probes. So the paper must never claim the phenomenon is unnoticed — only that no
   contract makes it *declarable, variable or comparable*.
4. **Methodology** — Gray's Benchmark Handbook; Papadopoulos et al. (IEEE TSE 2021); uBench's
   fixed-app critique (it parameterizes *topology*, we fix the *interface* and parameterize
   *startup dynamics*); RCAEval as a sibling pattern.

### §3 Requirements derived from the problems — ~900 words
**Claim:** the design answers §1's problems, one requirement per problem, and it is
answerable to a rubric fixed before the design.
**This is the move that separates a benchmark paper from a tool paper — do not cut it.**
**Under the problem-first framing, R1..Rn are derived from §1's measured problems, not from
Gray.** That is the change: each R-number names a problem from §1 and states what the design
must do about it, which is what makes Table T0 checkable rather than rhetorical.
**Gray and SPEC-RG become the method, not the authority.** Gray's four criteria (relevance,
portability, simplicity, scalability) and the SPEC-RG eight reproducibility principles — both
transcribed in `rubrics.md`, with the TSE paper on disk in `references/` — are cited as *how
the requirements were derived and audited*, not as the source of the right to prescribe.
Refer back by R-number in §4, §5 and §8 so the design stays visibly accountable.

### §4 Design: the interface contract — ~1,800 words
**Claim (RQ1):** five interfaces can be fixed without constraining internals.
**Evidence:** `docs/00-locked-definition-v3.md`, `docs/01-standard.md`. Metadata, Metrics,
Workload, Lifecycle, Fault. Two-layer conformance: Layer 1 pass/fail **behavioral**
conformance (an operation conforms by having its declared *effect*, not by existing at the
right name) — this is the part reviewers will find novel, so give it room; Layer 2 a
**profile** of separate values, never a single score, with the argument for why a single
score would be wrong here.
**Figure F1:** the five interfaces and the control/data-plane split (AD-1).
**New at journal length:** the per-interface operation tables that the 10-page version could
not carry. This is where the Standard stops being a claim and becomes readable as a spec.

### §5 Reference implementation — ~1,200 words
**Claim:** the contract is implementable, and reproducibly so.
**Evidence:** Go; single Helm chart; per-pod Prometheus scrape; CPU requests/limits on the
four domain services; pinned kind node image, no registry (AD-11); warm-up dial and startup
CPU burn; scale-out delay recorder and `warmjudge`. **Justify Go and kind against the
R-numbers from §3, never by preference** — a journal reviewer will ask.

### §6 Evaluation — ~3,200 words — **the core**
Measure *the benchmark itself*, and show it is sensitive to what it claims to vary.
Open with the experimental setup, the repetition counts, and *why that number of
repetitions* (SPEC-RG principle 1 asks for the explanation, not just the count).

- **§6.1 Conformance (E1) — ~500 words.** All five interfaces exercised end to end on a live
  cluster: Metadata internally consistent; Metrics reports offered and served as *distinct*
  values from separate counters; `set_rate` moves the offered rate; `scale` moves the replica
  count; `inject`/`clear` observable and reversible. **Table T1.** Measured 2026-12-14. A row
  with no positive evidence is UNPROVEN, not a pass — state that convention in the caption.
- **§6.2 Portability without internal constraint (E2, RQ2) — ~900 words.** `catalog` in Go,
  Java/Spring Boot, Node and Python, each passing the same `conformance.sh` with the Go
  original as oracle. First-capacity fraction and Ready-to-warmed gap: **0.97 / 26.2 s** (Go,
  3 reps, a bound not a mean), **0.53 / 215.6 s** (Node, 5 reps), **0.11 / 377.1 s** (JVM,
  5 reps); Python corroborates the fast class. One contract, warm-up differing ~14x.
  **Figure F2 — the paper's money figure.** Already measured. This is the cleanest result we
  own and the one a reviewer will remember.
- **§6.3 Measurement fidelity the Standard forces (E3, RQ3) — ~1,100 words.** Three
  sub-results, each a case where a conventional benchmark reports something wrongly:
  (a) *per-pod truth* — a single static ClusterIP scrape under-reads any service above one
  replica; summed per-pod served rate vs the generator's achieved rate at 3 replicas;
  (b) *offered != served* — four distinct values from four counters, never forced equal;
  (c) *Ready != able* — a cold JVM pod taking 100% of 200 req/s saturates, blows its 1 s
  `/healthz` budget and is **killed by its own liveness probe** while reporting Ready
  throughout. **Figure F3.** Unblocked: retro items 59, 62 and 63 are merged into
  `development` (`d07f0c2`, `a88ac25`).
- **§6.4 The benchmark discriminates (RQ4) — ~700 words.** Kubernetes HPA on CPU at warm-up
  `off` vs `jvm-like`, same offered-load profile replayed identically, 2 arms x 3 repeats,
  serialised. All six cells admitted, analyser PASSed comparability — profile, offered rate,
  HPA settings, image digest, runway and thresholds identical, only the preset differing.
  **Ready-to-warmed gap 6.30 s (`off`, range 0.93 s) vs 384.36 s (`jvm-like`, range 13.14 s)
  — 61x, no overlap between the arms' ranges.** Served-rate shortfall is 0.00 s in every
  cell of both arms, and declared-SLO violation separates the arms only weakly (0.00 s vs a
  2.00 s mean carried entirely by one cell at 6.00 s). **Report the two nulls as nulls.**
  **Figure F4**, already rendered to `paper/figures/F4-discrimination.svg` from
  `Benchmark/probe/runs/matrix-20261214T142353Z.json`. Re-render, never edit.
  This section establishes the *instrument*. §6.5 then uses it.

- **§6.5 What the benchmark reveals about existing autoscalers (RQ5) — ~1,100 words.**
  **NEW 2026-12-25 — the second contribution, and the one with work still to do.**
  **Design:** 2 autoscalers (Kubernetes HPA on CPU; KEDA on a Prometheus request-rate
  trigger) x 2 warm-up presets (`off`, `jvm-like`) x 3 repetitions = **12 cells, of which
  the 6 HPA cells are already measured** — the §6.4 matrix *is* the HPA half of this
  factorial. Only the 6 KEDA cells are outstanding. Report per cell: Ready-to-warmed gap,
  served-rate shortfall, declared-SLO violation time, replica trajectory, and time-to-recover.
  **Claim to make:** the two scalers respond differently to the *same declared* startup
  dynamic, and the difference is invisible to a benchmark application that cannot declare
  one. That is a finding about what the contract exposes.
  **Claim NOT to make:** that one autoscaler is better than the other. A ranking derived
  from one kind cluster on one machine is far more exposed to the external-validity threat
  in §8 than a "the benchmark reveals this" claim is, and it buys nothing the paper needs.
  Report the differences and attribute them; let the reader rank.
  **Figures F5** (replica trajectories per scaler x preset) **and F6** (the four measures
  across the factorial).
  **DRAKE must not appear here.** It is the IC2E 2027 paper's contribution; this paper uses
  existing, published autoscalers only, and IC2E will cite this paper for both the benchmark
  and these baselines.

### §7 Discussion — ~800 words — *new at journal length*
Answer RQ1–RQ4 by number. Then the two things a conference paper has no room for:
what the contract costs an implementer (four ports, measured effort), and what a consumer
can do with a declared startup dynamic that they cannot do without one.

### §8 Threats to validity — ~1,000 words — *its own section, by class*
Name the holes first; a reviewer who finds them unaided stops trusting the rest.
- **External — the lead risk.** One cluster, one machine, kind. No node autoscaler, no real
  cloud, node provisioning delay explicitly out of scope. **This is the most likely cause of
  a major revision** — see the open decision below.
- **Construct.** p95 carries no signal at 200 req/s: every observed latency falls inside the
  first Prometheus default histogram bucket (first edge 5 ms), so the published p95 is an
  interpolation artifact, not a measurement (Story 10.1, measured twice). Warm detection
  therefore rests on served-rate-per-CPU alone. **State this plainly and early** — it is a
  known defect with a known cause, and disclosing it is far cheaper than having it found.
- **Internal.** Presets encode the CPU knob only; the ramp table is a monotonic envelope of a
  non-monotonic curve. `go-like` is a bound, not a mean (3 reps, +/-30 s). **The warm
  baseline is load-dependent** — why calibration scales 2->3 rather than 1->2 and uses a
  median authority over two already-warm pods. Subtle, and it must be in the paper.
- **Conclusion.** No seeded arrival process.
- **Scope.** **The Evaluator does not exist.** Conformance is demonstrated by construction;
  the Evaluator is stated future work. Do not imply a tool that is one `README.md`.
Close with the **SPEC-RG eight-principle audit (E5) reported in the paper**, which few cloud
studies do — a differentiator, not housekeeping. **Not yet performed; see the work plan.**

### §9 Conclusion and future work — ~400 words
The Evaluator; **delay-aware autoscaling as the natural next consumer of the contract,
named in one neutral sentence and no more** (Decision C — do not motivate from it, do not
preview DRAKE's design); and the declared load-profile library as *design*, not result —
see the warning below.

### Data availability — ~100 words
Artifact plus the 48-run corpus with its `citable.txt` admission ledger. **No anonymization
needed** — JSS is single-anonymous, so the real repository URL can be cited.

**Total: ~12,300 words excluding references** (§6.5 adds ~1,100).

---

## What must NOT go in as a contribution

**Epic 9's declared load profiles and Epic 10's calibration records are declarations, not
results, and almost nothing in them resolves.** As of today: not one of the ten workload
families classifies; 1,593 of 1,593 candidate windows measure to `family: undecidable`; no
scenario file is writable by anyone; no split set is frozen or can be; no latency baseline
can be stamped valid, so CAP-4's episode reset stays refused for every runtime; and only one
of seven admission criteria resolves. Six of the seven thresholds are *provisional* and carry
no value.

That machinery is good engineering and it is honest about its own gaps — but a reviewer who
is told it is a contribution will ask what it measured, and the answer is "nothing yet".
**Cite it in §9 as designed future work, with the gaps named.** Do not build a claim on it.

---

## The one open decision, to settle before drafting §6

**Does the paper add a multi-node or real-cloud run?**

- **Add it.** Removes the lead external-validity threat. Costs cluster access, re-measurement
  of E2 and §6.4, and probably two weeks — which puts 31 January at risk.
- **Argue instead.** The contract is cluster-independent by construction; the kind run is its
  existence proof, not its validity claim; node provisioning delay is declared out of scope.
  Keeps 31 January, and accepts a likely major-revision round on exactly this point.

Recommendation: **argue, submit, and hold a multi-node run in reserve as the revision
response.** A major revision on a named, anticipated threat is a normal journal outcome and
a cheaper way to spend the two weeks than spending them pre-emptively.

---

## Work plan — target 31 January 2027

**Estimate corrected 2026-12-25.** A first pass put this at ~27 working days and moved the
target to 13 February. That was wrong: 16 of those 27 days were *writing*, costed as human
effort when the drafting is Claude's, and the cluster work was costed at 2 days when the
measured figure is ~3 hours. **31 January stands.**

**Measured, not assumed:** a probe cell is `measurement_seconds: 780` plus
`pre_roll_seconds: 90`, and the committed run directories put consecutive cells 25.4 and
25.5 minutes apart (`20261214T115139Z-off-r1` → `121708Z-off-r2` → `124232Z-off-r3`).
**6 KEDA cells ≈ 3 hours of cluster time.**

### What actually costs elapsed time

1. **Teaching the analyser a second factor — the real item.** It currently PASSes
   comparability by requiring profile, offered rate, **HPA settings**, image digest, runway
   and thresholds identical with only the preset differing. When the *scaler* is the
   variable that check breaks **by design**: a KEDA arm has no HPA settings of its own, it
   has a `ScaledObject` and KEDA generates the HPA beneath it. "Comparable" has to be
   redefined for the case where the controller itself is what varies, **without weakening the
   refusal that makes the analyser worth having** — it must still refuse to pool genuinely
   incomparable arms. This is a design decision, and it is the thing to start on.
2. **The SPEC-RG audit**, which needs the TSE paper's per-principle definitions in
   `references/` rather than `rubrics.md`'s slide annotations.
3. **Review turnaround — Achintha's and the supervisor's.** The only item that cannot be
   compressed, and the only reason to hold slack.

| # | Work | Gates | When |
|---|---|---|---|
| 1 | **Analyser: comparability across scaler x preset** | §6.5 | **first** |
| 2 | KEDA on the Helm chart + harness (lift `kubepredict`'s trigger config) | §6.5 | week 1 |
| 3 | Run the 6 KEDA cells (~3 h; the 6 HPA cells exist) | §6.5 | week 1–2 |
| 4 | SPEC-RG eight-principle audit (E5), performed and tabulated | §8 close | week 2 |
| 5 | Settle the multi-node decision below | §6, §8 | week 2 |
| 6 | Derive R1..Rn from §1's gap against `rubrics.md` | §3 + back-references | week 2 |
| 7 | Figures F1–F3 and T1; F5–F6 once the factorial completes | §4, §6 | week 2–3 |
| 8 | Draft §6 at full length incl. §6.5 — **first, and longest** | 1–3, 7 | week 3 |
| 9 | Draft §1–§5 to fit around §6 | 6 | week 3–4 |
| 10 | Draft §7, §8, §9; `elsarticle`, references, data availability | 4, 8 | week 4 |
| 11 | Internal review pass (`bmad-review`), then Achintha + supervisor | all | week 4–5 |

### The one risk that is a decision, not an estimate

**If Story 10.1's histogram defect must be *fixed* rather than disclosed, the schedule goes.**
Fixing it is an AD-4 change, needs an architecture note *and* a cardinality check against
Story 8.3's Prometheus limits, and then re-measurement — and `records.py` forbids re-stamping
any baseline from a widened histogram until the registered steadiness band resolves from a
declared tuning run, which is itself blocked. **Disclosing it in §8 costs a paragraph.**
Recommendation: disclose. It is a known defect with a known cause, measured twice, and
naming it is far cheaper than having a reviewer find it.

**Risk:** §6 is both the contribution and the longest section. Draft it first at full length,
then write §1 and §2 to fit around it — never the reverse.
