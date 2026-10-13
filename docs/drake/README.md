# DRAKE material in CloudBench

Snapshot taken on 2026-10-06 from the DRAKE repository (`Documentation/Architecture/`), which is the canonical copy.

DRAKE is a Kubernetes autoscaler operator. CloudBench is its test application and harness. These files describe what DRAKE needs from CloudBench. They do not change the Standard: the Locked Definition and the Standard documents are untouched, and extending the Standard for autoscaler evaluation is postponed without a date (DRAKE AD-21).

| Path | What it is |
| --- | --- |
| `ARCHITECTURE-SPINE.md` | The DRAKE architecture spine. The CloudBench-relevant decisions are DRAKE AD-20 to AD-30. Cite them as `DRAKE AD-n`, and CloudBench's own as `CB AD-n`. |
| `DRAKE-CHANGE-REQUEST.md` | The planned changes to the Reference Benchmark, written as a request for a plan, not as an approved scope. |
| `diagrams/benchmark-architecture.drawio` | The benchmark layer on top of CloudBench. |
| `diagrams/cloudbench-low-level.drawio` | CloudBench's control plane and data plane, with the DRAKE changes marked. Not yet rendered and checked in draw.io. |

Nothing here has been committed. Follow `AGENTS.md` for branches and commits.
