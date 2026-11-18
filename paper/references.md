# Reference PDFs — what we hold, and what is still missing

PDFs live in `paper/references/`, which is **gitignored**: copyright is not ours to
redistribute and the anonymised artifact mirror must not carry them. Same convention as
`~/github_projects/lit-review`, where PDFs are also untracked. This file is the tracked
record of what that directory should contain.

Naming follows the lit-review convention: `<firstauthor><year>__<Title_Words>.pdf`.

## Held (12)

| File | Cite as | Why we need it |
|---|---|---|
| `pham2026__TORAI_…` | **FSE 2026**, Proc. ACM Softw. Eng. 3, FSE130, DOI 10.1145/3808137 | ⭐ §1's primary source. §4.1 p.11 gives all three instrumentation figures verbatim |
| `pham2024__BARO_…` | arXiv 2405.09330 | Online Boutique at **12** services, against TORAI's 11 |
| `tan2026__FastFI_…` | arXiv 2601.14800, Tan et al., Wuhan Univ. | The Sock Shop tracing contradiction. **Claim still unread at source** — abstract does not cover it |
| `pham2024__RCAEval_…` | arXiv 2412.17015 | Sibling pattern: a benchmark defined by its telemetry contract |
| `dashtbani2025__Key_Considerations_…` | arXiv 2510.02585 | ⭐ §1's lifecycle evidence **and** the Ready-before-serving prior art |
| `dashtbani2026__Trace_Aware_…` | — | **Not yet in `related-work.md`.** Same first author; relevance unassessed |
| `xie2025__ScalerEval_…` | arXiv 2504.08308 | The mirror-image competitor §7 must confront head-on. **Unread** |
| `sinha2026__ContinuumBench_…` | arXiv 2609.08946 | The experimental-rigour bar to meet. **Unread** |
| `wanigasooriya2026__NimbusGuard_…` | arXiv 2604.11017 | Single-run HPA-vs-KEDA-vs-DQN; its weakness motivates our repetitions |
| `gan2019__DeathStarBench_…` | ASPLOS 2019, Gan, Zhang & Delimitrou | Shelf-1 benchmark application. **Unread** |
| `papadopoulos2019__…_SLIDES_lists_all_eight.pdf` | — | The authors' CompSys slides. **The only copy we hold that lists all eight principles** (slides 5–6) |
| `papadopoulos2020__…_ICSE20_one_page_extended_abstract.pdf` | ICSE '20 | One page; states the count, not the list |

Both rubrics (SPEC-RG's eight, Gray's four) are transcribed in `rubrics.md` so §2 and §8 are
draftable without the paywalled sources.

## Missing, and why each matters

| Paper | Blocks | Status |
|---|---|---|
| **TeaStore**, von Kistowski et al., MASCOTS'18, DOI 10.1109/MASCOTS.2018.00030 | §2's structural template — `PLAN.md` calls it the shape to copy, and its "distinct performance traits" argument is the precedent for our four-runtime port | No free PDF found. IEEE Xplore / ACM DL / ResearchGate request. **Needs university access.** Do not confuse with the shorter ICPE'19 companion paper of a similar name |
| **µBench**, Detti, Funari & Petrucci, *IEEE TPDS* 34(3):968–980, 2023, DOI 10.1109/TPDS.2023.3236447 | §7's closest motivational sibling — fixed apps are good for realism, bad for sensitivity analysis | The authors' host `netgroup.uniroma2.it` is **unreachable** (connection fails, not a 404). Retry later or use IEEE Xplore |
| **Papadopoulos et al., TSE 2021** full text, DOI 10.1109/TSE.2019.2927908 | §8's audit — the eight principles are transcribed in `rubrics.md` from the slides, but per-principle *definitions* want the paper | Paywalled. The SPEC-RG technical report the slides link to is a free alternative worth finding |
| **Gray (ed.)**, *The Benchmark Handbook*, Morgan Kaufmann 1993 | §2's four criteria | 1993 book, no free PDF. Criteria are stable across secondary sources; cite the book as the field does |

## Reading queue, highest value first

1. **ScalerEval** — §7 must confront it directly and we have only its abstract. It is the
   mirror image of this work: it standardises the autoscaler side and takes the benchmark as
   given. Reading it properly is what stops §7 reading as a dismissal.
2. **TeaStore** — the whole paper's structure is modelled on it, sight unseen.
3. **FastFI** §-by-§ for the Sock Shop tracing sentence, so the §1 disagreement rests on two
   papers read at source rather than one paper and a search summary.
4. **ContinuumBench** — to state honestly what rigour bar we are and are not meeting on a
   single-node kind cluster.
5. **dashtbani2026 Trace-Aware** — unassessed, same author as a key citation.
