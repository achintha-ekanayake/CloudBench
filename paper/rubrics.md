# The two rubrics §2 states before the design, and §8 audits against

`OUTLINE.md` §2 is the move that separates a benchmark paper from a tool paper: the design
must be answerable to a rubric fixed *before* it. These are those rubrics, recorded here so
§2 and §8 can be drafted without re-deriving them, and so every R-number in the paper points
somewhere real.

---

## SPEC-RG — eight methodological principles

**Cite:** A. V. Papadopoulos, L. Versluis, A. Bauer, N. Herbst, J. von Kistowski,
A. Ali-Eldin, C. L. Abad, J. N. Amaral, P. Tůma, A. Iosup, "Methodological Principles for
Reproducible Performance Evaluation in Cloud Computing," *IEEE Transactions on Software
Engineering*, vol. 47, no. 8, pp. 1528–1543, 2021. DOI 10.1109/TSE.2019.2927908. Work
coordinated by the SPEC Cloud Research Working Group.

**Read at source 2026-11-19** from the authors' CompSys presentation (slides 5–6), which
enumerates all eight. The TSE paper itself is paywalled and the ICSE'20 version in
`references/` is a one-page extended abstract that states the count but not the list.

| # | Principle | What it asks for (from the slides' own annotations) |
|---|---|---|
| 1 | **Repeated experiments** | Number of repetitions, and an explanation of *why* that number |
| 2 | **Workload and configuration coverage** | Software parameters, hardware configuration, resources allocated; explore their impact, possibly randomised |
| 3 | **Experimental setup description** | Software and version, data, hardware, and any other load-bearing detail such as topology |
| 4 | **Open access artifact** | The software, and a representative subset of the data |
| 5 | **Probabilistic result description** | Report measured performance probabilistically, not as a single figure |
| 6 | **Statistical evaluation** | |
| 7 | **Measurement units** | |
| 8 | **Costs** | |

**Why auditing against this is a differentiator, not housekeeping.** The same paper reports a
systematic literature review of top conferences and journals 2012–2017 and finds that *few*
published cloud-performance studies follow these principles — its own Figure 1 shows most
reviewed papers scoring "No" on repeated experiments, independent experiments, statistical
evaluation and measurement units. A paper that audits itself against the rubric and reports
the result is doing something the field mostly does not.

**Where we already stand (to be filled in properly for §8/E5):** principles 1–4 are largely
discharged by existing evidence — the repeat counts chosen from a pilot's observed spread
(Story 8.7), the pinned kind node image and no-registry setup (AD-11), and the `citable.txt`
admission ledger that names and excludes superseded runs with reasons. Principle 5 is where
`go-like` being *a bound, not a mean* has to be stated. Principle 8 (costs) is the one with
no evidence at all today.

---

## Jim Gray — four criteria for a domain-specific benchmark

**Cite:** J. Gray (ed.), *The Benchmark Handbook for Database and Transaction Processing
Systems*, Morgan Kaufmann, 1993.

| Criterion | Gray's sense |
|---|---|
| **Relevance** | It must measure the performance aspects that matter to the largest number of users of that domain |
| **Portability** | It must be reusable across different implementations and vendors |
| **Simplicity** | It must be feasible, and must not demand excessive resources |
| **Scalability** | It must adapt to small and large systems alike |

Gray's own point, worth making in §2: **the four criteria are in mutual conflict.** A
benchmark cannot maximise all of them, so stating which trade-off a design takes is part of
being answerable to the rubric.

**No free PDF of the handbook exists** (1993 book). The four criteria are stable and
near-universally quoted in this form across secondary sources; cite the book directly, as the
field does. **To do if a reviewer-proof quotation is wanted:** get the handbook's own wording
through the university library.

---

## How these map onto the paper

- **§2** states both rubrics up front and derives R1..Rn from §1's gap, so §3's design and
  §5's measurements are accountable to numbered requirements.
- **§5** refers back to the R-numbers rather than re-arguing the motivation.
- **§8** reports the SPEC-RG audit as a result, including the principles we do *not*
  discharge. Naming principle 8 (costs) as unaddressed is worth more than quietly omitting it.
