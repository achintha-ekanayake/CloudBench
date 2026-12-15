# Probe budgets for a latency fault

What the render-time guard (SPEC CAP-2) compares a configured delay against, and why it is not the quantity AD-26's startup-burn guard already computes.

## The quantity

A steady-state network fault is bounded by a probe's **per-probe timeout**, not by a startup deadline. A pod that is already Ready leaves its Service after `failureThreshold` consecutive readiness failures; each individual failure happens when that probe's HTTP request exceeds `timeoutSeconds`. So the delay must keep one probe round trip inside `timeoutSeconds` — the failure count and period decide only how fast the pod leaves once probes are already failing, not whether they fail.

AD-26's `cloudbench.warmup.probeBudget` computes `initialDelaySeconds + (failureThreshold - 1) × periodSeconds` — the window a pod has to become ready *at startup*, 12s for catalog. A fault applies to a pod that is long past that window. Reusing it would compare a delay against a deadline it has nothing to do with, and would pass delays 12× too large.

## The cost of one probe under netem

`faultexec.go:58` applies `tc qdisc add dev eth0 root netem delay <d>` — an **egress** root qdisc. Inbound packets are not delayed. One kubelet probe therefore pays the delay on:

| packet | direction | delayed |
|---|---|---|
| SYN | kubelet → pod | no |
| SYN-ACK | pod → kubelet | **yes** |
| ACK + request | kubelet → pod | no |
| response | pod → kubelet | **yes** |

so roughly `2 × d` plus the handler's own time, against `timeoutSeconds`. A response split across more than one segment pays the delay per segment, and a pod under load adds queueing, so `2 × d` is a floor on the cost rather than the cost. **The multiplier that ships is the measured one** — this table says which packets are in play, not what the safe value is.

## Current figures

Every probe the guard would read sits at Kubernetes' default `timeoutSeconds: 1`, because the chart's `probes:` block is a closed three-key set that cannot express it.

| service | readiness (initial/period/threshold) | liveness (initial/period/threshold) | per-probe timeout | where the figures live |
|---|---|---|---|---|
| frontend | 2 / 5 / 3 | 5 / 10 / 3 | 1s (default) | `values.yaml` `probes:` |
| catalog | 2 / 5 / 3 | 65 / 10 / 3 | 1s (default) | `values.yaml` `probes:` |
| checkout | 2 / 5 / 3 | 65 / 10 / 3 | 1s (default) | `values.yaml` `probes:` |
| orders | 2 / 5 / (3, default) | see template | 1s (default) | **literals in `orders-deployment.yaml`** — must move |

Two consequences:

1. **The budget is uniform at 1s today**, so "the tightest budget among faultable services" picks no service in particular. It becomes service-specific only when someone makes a timeout configurable — at which point the guard must read it rather than assume the default. Computing it per service anyway is what keeps that change a one-line edit instead of a redesign.
2. **Liveness is in scope, not only readiness.** A delayed `/healthz` that misses its own 1s timeout restarts the container, which is strictly worse than leaving the endpoints — and E1 refuses a run outright if any domain service shows a restart on the request path (`conformance/README.md`, refusal 4). The guard reads both probes and bounds against the tighter.

## Failure message

A refused render names the service, which probe bound it, the configured delay, the per-probe cost it implies and the timeout it breaches — the same shape as the startup-burn guard's messages, which also name the file so Helm's own attribution does not send an author to the wrong template.
