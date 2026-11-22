# Reference PDFs — what we hold, and what is still missing

PDFs live in `paper/references/`, which is **gitignored**: copyright is not ours to
redistribute and the anonymised artifact mirror must not carry them. Same convention as
`~/github_projects/lit-review`, where PDFs are also untracked. This file is the tracked
record of what that directory should contain.

Naming follows the lit-review convention: `<firstauthor><year>__<Title_Words>.pdf`.

## Held (15)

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
| `papadopoulos2021__…_TSE.pdf` | **IEEE TSE 47(8):1528–1543, 2021**, DOI 10.1109/TSE.2019.2927908 | ⭐ §8's rubric, full text. Supersedes the two partial copies below |
| `papadopoulos2019__…_SLIDES_lists_all_eight.pdf` | — | The authors' CompSys slides; where the eight principles were first transcribed (slides 5–6) |
| `papadopoulos2020__…_ICSE20_one_page_extended_abstract.pdf` | ICSE '20 | One page; states the count, not the list |
| `kistowski2018__TeaStore_…_MASCOTS.pdf` | **MASCOTS 2018**, p. 223, DOI 10.1109/MASCOTS.2018.00030, Univ. Würzburg | ⭐ §2's structural template. Verified as the MASCOTS paper, **not** the shorter ICPE'19 companion. Five services "each featuring unique performance characteristics"; demonstrated in three contexts (performance modeling, cloud resource management, energy efficiency) — the three-case-study shape `PLAN.md` copies |
| `detti2023__uBench_…_TPDS.pdf` | **IEEE TPDS 34(3):968–980, 2023**, DOI 10.1109/TPDS.2023.3236447 | §7's closest motivational sibling: fixed apps are good for realism, bad for sensitivity analysis |

Both rubrics (SPEC-RG's eight, Gray's four) are transcribed in `rubrics.md` so §2 and §8 are
draftable without the paywalled sources.

## Missing

| Paper | Blocks | Status |
|---|---|---|
| **Gray (ed.)**, *The Benchmark Handbook*, Morgan Kaufmann 1993 | §2's four criteria | 1993 book, no free PDF. The criteria are stable across secondary sources and transcribed in `rubrics.md`; cite the book as the field does. Only needed if a reviewer-proof direct quotation is wanted — university library |

Everything else is on disk.

## How the IEEE ones were fetched

Via `~/github_projects/lit-review/Logs_csv/multifetch/fetch_ieee.py` (curl_cffi with Chrome
impersonation), against a Netscape cookie jar exported from a browser signed in through the
institution.

**The trap, which cost one failed attempt here:** sending the *whole* exported jar returns
**HTTP 418** "Unusual Traffic Detected". That is not bot detection you cannot pass and not a
rate limit — it is triggered by the stale F5/bot-management cookies in the export (`TS*`,
`aws-waf-token`, `AWSALBAPP*`, `CloudFront-*`, `osano*`, `hum_ieee_*`, `ipList`). The script
whitelists only the identity cookies — `ERIGHTS`, `WLSESSION`, `xpluserinfo`, `JSESSIONID`,
`seqId`, `fp`, `_zitok` — and then the warm-up returns 200 and the PDFs come down. The
script's own docstring documents this; read it before concluding IEEE is unreachable.

Cookie jars are session credentials: keep them outside both repos and destroy them after the
run. Three papers is ordinary personal research use; do not point this at a long manifest
from here.

## Reading queue, highest value first

1. ~~ScalerEval~~ — **done 2026-11-19**, see `related-work.md`. Their challenge 3 pre-empts our thesis; the surviving distinction is reset-to-repeatable vs declare-and-vary.
   mirror image of this work: it standardises the autoscaler side and takes the benchmark as
   given. Reading it properly is what stops §7 reading as a dismissal.
2. **TeaStore** — now on disk; the whole paper's structure is modelled on it and it is still unread beyond the abstract.
3. **FastFI** §-by-§ for the Sock Shop tracing sentence, so the §1 disagreement rests on two
   papers read at source rather than one paper and a search summary.
4. **ContinuumBench** — to state honestly what rigour bar we are and are not meeting on a
   single-node kind cluster.
5. **dashtbani2026 Trace-Aware** — unassessed, same author as a key citation.
