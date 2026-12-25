# Paper 1 — structure design

**Status: SUPERSEDED 2026-12-25 by `OUTLINE-JOURNAL.md`.** The CCGrid deadline (1 Dec)
passed unsubmitted and the venue is now a Q1 journal (`PLAN.md` §8b), so this document's
10-pages-inclusive budget, its IEEE two-column assumptions and its double-blind obligations
no longer apply. **Kept for its per-section claim-and-evidence analysis, which carries over
unchanged** — and for the status notes recording what was measured when. Read it for what
each section must prove; read `OUTLINE-JOURNAL.md` for the structure and the budget.

---

**Original status:** design, 2026-11-18. Supersedes `PLAN.md` §2's structural analysis by
turning it into an outline with per-section claims, evidence and a page budget.

**Target:** CCGrid 2027 (IEEE/ACM Int. Symp. on Cluster, Cloud and Internet Computing),
Track 5 *Performance Modeling, Analysis, and Optimization* (names benchmarking explicitly).
Abstract **24 Nov 2026**, paper **1 Dec 2026**, notification 1 Feb 2027, camera-ready
16 Mar 2027, conference 24–27 May 2027, Dallas–Fort Worth (in-person presentation required).

**Hard format constraints — different from the ICPE plan:**

| | ICPE (lapsed) | CCGrid 2027 |
|---|---|---|
| Pages | 10 *excluding* refs | **10 including refs, figures, tables** |
| Template | ACM double-column | **IEEE conference** |
| Review | double-anonymous | **double-blind** (same obligations) |
| Camera-ready extra | +2 pages to de-anonymize | +2 pages purchasable, excluding refs |

The inclusive page count is the binding constraint: ~1.5–2 pages of content must go
relative to PLAN.md's assumptions. The budget below is built to 10 inclusive.

---

## Scope split (Decision B3, settled 2026-11-18)

**Paper 1 (this document).** The benchmark is the subject. Contribution: the Standard, the
Reference Benchmark as its existence proof, portability across four runtimes under one
unchanged contract, and the Ready-to-warmed gap as a measurable the Standard makes
available. Autoscalers appear only as a *discriminating probe* in §6 — one short study, no
ranking claim. Consistent with `docs/00-locked-definition-v3.md` §1; no locked-doc change.

**Paper 2 (later).** The three-autoscaler comparison proper: HPA on CPU, KEDA on a
Prometheus request-rate trigger, and a predictive/RL scaler. 3 scalers x 3 warm-up presets
x >=3 repetitions. Target ICPE Emerging Research (1 Feb 2027) or a full venue mid-2027.
This is where a ranking claim is allowed to live, and it is where the RL scaler's build
cost belongs. Design lives in `paper/E4-DESIGN.md` when written.

**Consequence for the 1 Dec deadline:** paper 1 rests on evidence already measured
(E1–E3, E5). Nothing in it requires the RL scaler, KEDA, or the 27-run matrix.

---

## Section outline

Each row states what the section must *claim*, what evidence discharges it, and its budget.
A section whose evidence column is empty is not yet writable.

### §1 Introduction — 1.25 pp
**Claim:** benchmark applications are measured constantly and specified never, and that gap
blocks a named research activity.
**Evidence (all published, none ours):** interface heterogeneity — each application needs
its own custom benchmark implementation; instrumentation is partial per-app (Online Boutique
7 of 11 services traced, Sock Shop not instrumented at all); papers disagree on what the
apps even are (Sock Shop 15 vs 11 services, Online Boutique 12 vs 11, Train Ticket 41 vs
68); Dashtbani & Tahvildari (arXiv 2510.02585) show benchmark-side lifecycle properties
degrade autoscaler performance and call for lifecycle-aware engineering without proposing a
contract.
**Figure:** none. Prose only — the page budget cannot afford a motivating figure.
**Guard:** the delay-aware-autoscaler motivation stays out entirely (Decision C).

### §2 Requirements — 0.75 pp
**Claim:** the design is answerable to a stated rubric, fixed before the design.
**This is the move that separates a benchmark paper from a tool paper. Do not cut it.**
**Evidence:** Jim Gray's four criteria (relevance, portability, simplicity, scalability) from
the Benchmark Handbook; the SPEC-RG / Papadopoulos et al. (IEEE TSE 2019) eight
reproducibility principles. Derive R1..Rn from §1's gap, and refer back to them by number in
§3 and §5 so the design is visibly accountable.
**Figure:** none. A compact numbered list.

### §3 The Standard — 1.5 pp
**Claim:** five interfaces can be fixed without constraining internals.
**Evidence:** `docs/00-locked-definition-v3.md`, `docs/01-standard.md`. Metadata, Metrics,
Workload, Lifecycle, Fault. Two-layer conformance: Layer 1 pass/fail *behavioral*
conformance (an operation conforms by having its declared effect, not by existing at the
right name); Layer 2 a *profile* of separate values, never a single score.
**Figure F1:** the five interfaces and the control/data-plane split (AD-1). One column wide.
**Positioning sentence, early and explicit:** we are not a seventh demo application. Say it
in §1 and repeat it here, or reviewers will read us as one.

### §4 Reference implementation — 1.0 pp
**Claim:** the contract is implementable, and reproducibly so.
**Evidence:** Go; single Helm chart; per-pod Prometheus scrape (Story 8.1); CPU
requests/limits on the four domain services (8.2); pinned kind node image, no registry
(AD-11); warm-up dial and startup CPU burn (8.4, 8.11); scale-out delay recorder and
`warmjudge` (8.5, 8.12). Justify Go and kind against R-numbers from §2, not by preference.

### §5 Characterization — 2.75 pp — **the core**
Measure *the benchmark itself*, and show it is sensitive to what it claims to vary.

- **§5.1 Conformance (E1) — 0.5 pp.** All five interfaces exercised end to end on a live
  cluster: Metadata internally consistent; Metrics reports offered and served as *distinct*
  values from separate counters; `set_rate` moves the offered rate; `scale` moves the
  replica count; `inject`/`clear` observable and reversible. **Table T1.**
  *Status: needs a clean scripted run — ~0.5 day, not yet done.*
- **§5.2 Portability without internal constraint (E2) — 1.0 pp.** `catalog` in Go, Java/
  Spring Boot, Node and Python, each passing the same `conformance.sh` against the Go
  original as oracle. First-capacity fraction and Ready-to-warmed gap: **0.97 / 26.2 s**
  (Go, 3 reps, a bound not a mean), **0.53 / 215.6 s** (Node, 5 reps), **0.11 / 377.1 s**
  (JVM, 5 reps); Python corroborates the fast class ~18.5 s faster than the Go-like preset
  declares. One contract, warm-up differing ~14x.
  **Figure F2 — the paper's money figure.** Already measured.
  *This is the cleanest result we own and the one a reviewer will remember.*
- **§5.3 Measurement fidelity the Standard forces (E3) — 1.25 pp.** Three sub-results, each
  a case where a conventional benchmark reports something wrongly:
  (a) *per-pod truth* — a single static ClusterIP scrape under-reads any service above one
  replica; summed per-pod served rate vs the generator's achieved rate at 3 replicas;
  (b) *offered != served* — four distinct values from four counters, never forced equal;
  (c) *Ready != able* — the sharpest anecdote we own: a cold JVM pod taking 100% of
  200 req/s saturates, blows its 1 s `/healthz` budget and is **killed by its own liveness
  probe**, while reporting Ready throughout. **Figure F3.**

### §6 The benchmark discriminates — 0.75 pp
**Claim:** a consumer's behaviour changes measurably with the declared startup dynamics —
therefore a benchmark that cannot declare or vary startup delay cannot support a fair
comparison. **This is a claim about benchmarks, not about autoscalers.**
**Evidence:** one short study. Kubernetes HPA on CPU (chart support committed on
`feature/autoscaler-experiment-harness`, 7 tests green) at warm-up `off` vs `jvm-like`, same
offered-load profile, replayed identically, >=3 repetitions. Report SLO violation time and
the Ready-to-warmed gap the scaler was blind to. **Figure F4.**
**Framing guard:** if a sentence here starts to read as HPA-vs-KEDA, it is wrong. No
ranking. KEDA and the RL scaler are paper 2.
*Status: **measured 2026-12-14.** 2 arms x 3 repeats, serialised, all six cells admitted
(`is_measurement: true`) and the analyser PASSed comparability -- profile, offered rate, HPA
settings, image digest, runway and thresholds identical, only the preset differing.
Ready-to-warmed gap: **6.30 s mean** (`off`, range 0.93 s) against **384.36 s** (`jvm-like`,
range 13.14 s) -- 61x, with no overlap between the arms' ranges. Served-rate shortfall is
0.00 s in every cell of both arms, and declared-SLO violation separates the arms only weakly
(0.00 s against a 2.00 s mean carried entirely by one cell at 6.00 s). **The gap is F4; the
other two figures must be reported as not separating the arms.** Data:
`Benchmark/probe/runs/matrix-20261214T142353Z.json`. **Figure rendered 2026-12-14:**
`paper/figures/F4-discrimination.svg` with its caption beside it, drawn from that artifact
by `Benchmark/probe/render-f4.py` -- three panels, the gap plus the two nulls, each null
labelled as not separating the arms. Re-render rather than edit; `make check-probe` fails if
the committed SVG is not what the committed matrix renders to.*

### §7 Related work — 0.75 pp
Three shelves, per `related-work.md`:
1. **Benchmark applications** — DeathStarBench, TeaStore, Train Ticket, Sock Shop, Online
   Boutique, uSuite. We are the contract they would each satisfy, not a competitor.
2. **Autoscaler evaluation harnesses — the real collision.** **ScalerEval** (arXiv
   2504.08308) standardises the *autoscaler* side and takes the benchmark app as given.
   **Read in full 2026-11-19: their challenge 3 already names benchmark-side inconsistency
   as a source of "unfairness across different auto-scalers".** Concede that, then draw the
   line where it actually falls: their fix is to *reset* the application to a repeatable
   state; a reset is blind to whether the restarted pods can yet carry load, and a
   repeatable application still cannot *declare or vary* its startup dynamics. The two
   compose rather than compete — say so. See `related-work.md` for the quote and phrasing.
   **ContinuumBench** (arXiv 2609.08946) — the rigour bar; distinguish on scope.
   **NimbusGuard** (arXiv 2604.11017) — single-run, which is the weakness repetitions answer.
3. **Methodology** — Gray; Papadopoulos et al.; uBench's fixed-app critique (it
   parameterizes *topology*, we fix the *interface* and parameterize *startup dynamics* —
   they compose rather than compete); RCAEval as a sibling pattern.

### §8 Limitations and reproducibility — 0.5 pp
Name the holes first; a reviewer who finds them unaided stops trusting the rest.
One cluster, one machine, kind — no node autoscaler, no real cloud, node provisioning delay
explicitly out of scope. p95 carries no signal at 200 req/s (every runtime inside the first
histogram bucket), so warm detection rests on served-rate-per-CPU alone. Presets encode the
CPU knob only; the ramp table is a monotonic envelope of a non-monotonic curve. `go-like` is
a bound, not a mean (3 reps, +/-30 s). **The warm baseline is load-dependent** — why
calibration scales 2->3 rather than 1->2 and uses a median authority over two already-warm
pods; subtle, and it must be in the paper. No seeded arrival process. **The Evaluator does
not exist** — conformance is demonstrated by construction, and the Evaluator is stated
future work. Do not imply a tool that is one `README.md`.
Plus the SPEC-RG eight-principle audit (E5) reported *in the paper*, which few cloud studies
do — a differentiator, not housekeeping.

### §9 Conclusion and availability — 0.25 pp
Anonymized artifact (anonymous.4open.science or a scrubbed Zenodo deposit with commit
metadata and `Co-Authored-By` lines stripped) + the 48-run corpus with its `citable.txt`
admission ledger. CCGrid has a separate Call for Artifacts — target it.

### References — ~0.9 pp
Inside the 10. Budget ~25–30 entries; IEEE style is compact.

**Total: 10.0 pp inclusive.**

---

## What must happen before a figure is defensible

Three Epic 8 retrospective items are **paper-blocking**, and `PLAN.md` §6 is right that an
unpinned floor is a number we cannot defend in review:

- **Item 62** — pin all three served-load floors by value, with a boundary-straddling
  behavioural case per implementation. Two of the three survive any value today.
- **Item 63** — state the statistic each served-load site computes, and correct `reset.go`'s
  claim that it is `check-run.py`'s rule 6 and its measured floor; that floor was calibrated
  on whole-run averages and is applied to one windowed round.
- **Item 59** — close the three live-vs-replay divergences: stamp a round index on every
  sample row and group on it, judge every recovered round boundary including empty ones, and
  compute sustained only from the stamped interval.

Branch: `bugfix/epic-8-retro-findings`. These gate §5.3 and §6, not §5.2.

## Ordered work queue to 1 Dec

| # | Work | Gates | Est. |
|---|---|---|---|
| 1 | Items 62, 63, 59 (`bugfix/epic-8-retro-findings`) | §5.3, §6 figures | 1.5 d |
| 2 | E1 scripted conformance run + T1 | §5.1 | 0.5 d |
| 3 | §6 probe: HPA at `off` vs `jvm-like`, >=3 reps | §6, F4 | 1.5 d |
| 4 | Abstract registration (**24 Nov**) | — | 1 h |
| 5 | SPEC-RG 8-principle audit | §8 | 0.5 d |
| 6 | Draft §1–§4 | — | 2 d |
| 7 | Draft §5–§9, figures F1–F4, T1–T2 | 1–3, 5 | 2.5 d |
| 8 | Anonymized artifact | §9 | 0.5 d |
| 9 | Internal review pass, trim to 10 inclusive | all | 1 d |

Risk: the inclusive page limit bites hardest on §5, which is where the contribution lives.
Draft §5 first at full length, then cut §1 and §7 to fit — never §2, which is what makes
this a benchmark paper rather than a tool paper.
