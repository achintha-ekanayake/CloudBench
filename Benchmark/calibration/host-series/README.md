# Host and co-tenant series (Story 10.4b, Phase 2a)

Read this before quoting anything from `host-series-*.jsonl`.

Written by `monitor-host.sh`, a read-only 5-second sampler started **after**
the campaign was already running. `*.meta.json` records when monitoring
began: **2026-12-25T19:39:00Z**, during attempt 7 of 24.

## What the co-tenant readings cover

**No attempt has a co-tenant measurement.** The co-tenant
(`drake-teastore-control-plane`) exited at 2026-12-25T19:40:02.5Z, 62 seconds
after monitoring began, so only **13 samples carry a reading** — and they
capture its *shutdown*, not steady operation:

| | first | last |
|---|---|---|
| memory | 4.88 GiB | 1.69 GiB |
| CPU over the 65 s window | \-- | 0.2225 cores |
| throttled | 0 µs | 157083 µs |

Attempts 1–7 ran with the co-tenant present and **unmeasured**; attempts 8–24
ran without it. No attempt straddles the boundary. Nothing is imputed for the
earlier attempts.

## A defect in the committed data

The remaining **547** `co_tenants` entries, from 19:40:05Z to 20:25:54Z,
carry the container's **name with null fields**: the cgroup was gone but the
entry was still emitted. A consumer counting entries would read the co-tenant
as present until 20:25:54Z, which is false — it exited at 19:40:02Z. Filter
on `usage_usec != null`, not on the entry's presence.

`monitor-host.sh` now omits an unreadable entry instead. The committed series
is left as it was recorded.

## What this series cannot establish

It postdates the campaign's start, so it cannot show that earlier attempts
were isolated, and it does not establish that the co-tenant was historically
active. Host isolation is recorded as a **prerequisite for future
authoritative calibration measurements**, not as a property of this campaign:
Phase 2a is a diagnostic investigation under shared-host conditions and
cannot certify compliance with the ratified isolation condition.
