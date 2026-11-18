# ICPE 2027 abstract registration — ready to paste

**Deadline: Monday 9 November 2026, AoE.** AoE means the deadline expires at the end of
9 Nov in the last timezone on earth — so you have until roughly midday UTC on 10 Nov.
Submit via the ICPE 2027 HotCRP site linked from the research-paper-track page.

**Track:** Research. **Paper type:** Regular Research Paper (not EERCS — the contribution
is an artifact and a contract, not an empirical study of existing systems).

---

## Naming under double-anonymous review — read before pasting

ICPE 2027 is double-anonymous and requires that "any code or repository must not reveal
authors' identities." The project's public repository sits at a URL containing the author's
name, so:

- **Do not use the name "CloudBench" in the submission.** It is already publicly
  attributable — a search ties it to the repository and therefore to you. Use a neutral
  placeholder and restore the real name in the camera-ready (which is explicitly allowed to
  add up to 2 pages to de-anonymize).
- The title and abstract below use **no system name at all**, which is the cleanest option
  and costs nothing at abstract-registration time.
- The artifact link in the full paper must be an anonymized mirror
  (anonymous.4open.science, or a scrubbed Zenodo deposit with commit metadata and
  `Co-Authored-By` lines stripped).

---

## Title

> **Ready Is Not Capacity: A Behavioral Conformance Contract for Kubernetes Benchmark
> Applications**

Alternates, if you prefer a plainer register:

- Specifying the Benchmark: A Five-Interface Conformance Contract for Kubernetes Benchmark Applications
- What Benchmark Applications Should Be Required to Expose, and Why It Changes Measurements

---

## Abstract — primary (paste this)

~215 words.

> pl

**Note on the last sentence.** It describes the case study's *design*, not an asserted
result, so it stays honest if Wednesday's pilot shows weaker separation than expected. Do
not strengthen it to claim a ranking change until the pilot data is in.

---

## Abstract — fallback (if you decide today to drop the autoscaler case study)

Replace the final paragraph with:

> The contract makes measurable a property existing benchmark applications cannot express:
> the interval between a pod reporting readiness and that pod carrying its share of offered
> load. We measure this gap across four runtime classes from a corpus of controlled runs
> with published admission criteria, find it spans an order of magnitude, and audit the
> whole apparatus against established methodological principles for reproducible cloud
> performance evaluation.

---

## Keywords / topics to select in HotCRP

Benchmarking; benchmark suites; microservices; container orchestration; Kubernetes;
cloud performance evaluation; reproducibility; autoscaling (as application area).

---

## Claims the abstract makes, and what backs each one

Checked before registration so nothing here is a promise we cannot keep.

| Claim                                                             | Backing                                                                              | State                   |
| ----------------------------------------------------------------- | ------------------------------------------------------------------------------------ | ----------------------- |
| Five fixed interfaces, two-layer conformance, profiles-not-scores | `docs/00-locked-definition-v3.md`, `docs/01-standard.md`                         | Done                    |
| Reference implementation satisfies the contract                   | Epics 1–6 and 8, all stories closed                                                 | Done                    |
| One service ported to three further runtimes                      | Story 8.6 — Java/Spring Boot, Node, Python, each passing `conformance.sh`         | Done                    |
| Ready-to-warmed gap measurable per runtime                        | Stories 8.5/8.12 recorder + `warmjudge`; Story 8.7 presets                         | Done                    |
| Gap spans an order of magnitude                                   | 26.2s / 215.6s / 377.1s across Go-like / Node-like / JVM-like                        | Done — 16 citable runs |
| Published disagreement on service counts, instrumentation gaps    | Secondary sources in `related-work.md`; **must be traced to primary papers** | To verify               |
| Lifecycle properties dominate autoscaler outcomes                 | Dashtbani & Tahvildari, arXiv 2510.02585                                             | To read                 |
| Off-the-shelf autoscalers as instruments                          | **Not built.** HPA + KEDA harness is this week's work                          | To do                   |
| Methodological-principles audit                                   | SPEC-RG / Papadopoulos et al. eight principles                                       | To do                   |

Two paper-blocking repo items, from the Epic 8 retrospective: action items **62** (pin all
three served-load floors by value) and **63** (state the statistic each floor sits on). An
unpinned floor is a number that cannot be defended in review. Close these before any figure
derived from them goes in the paper.
