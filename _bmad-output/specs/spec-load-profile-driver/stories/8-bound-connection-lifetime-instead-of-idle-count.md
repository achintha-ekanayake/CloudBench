---
title: 'Bound connection lifetime instead of idle count on both high-rate hops'
type: 'feature'
created: '2026-09-22'
status: 'done'
baseline_revision: 'ff62ed3edcf6d46c485de6c5fda4ec44f15d26b9'
review_loop_iteration: 0
followup_review_recommended: true
context:
  - '{project-root}/_bmad-output/specs/spec-load-profile-driver/SPEC.md'
  - '{project-root}/_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md'
warnings: ['oversized']
deferred:
  - summary: >-
      Frontend's downstream idle-pool size (1000) is a copy of the generator's
      in-flight cap, kept in sync only by a comment, and its test asserts the
      value against the same constant.
    evidence: |-
      Raised by the blind-hunter, edge-case-hunter and intent-alignment layers. frontend cannot derive the
      value from workloadgen without coupling; a cross-package guard test could pin both, or the value could
      come from configuration. If the generator's cap is raised, frontend's pool silently stops covering it.
    location: >-
      Benchmark/cmd/frontend/main.go
    severity: low
  - summary: >-
      The shared client clones http.DefaultTransport and so inherits Proxy from the pod environment; an HTTP_PROXY
      without a NO_PROXY covering cluster Services would bound the proxy connection, not the pod connection.
    evidence: |-
      Raised by the edge-case-hunter. Pre-existing: the two clients this package replaces cloned the same
      default. Not reachable in the current topology (no proxy env in the chart). Fix, if picked up: set
      Proxy to nil for in-cluster clients.
    location: >-
      Benchmark/internal/httpclient/httpclient.go
    severity: low
---

<intent-contract>

## Intent

**Problem:** AD-3 requires every inter-service `http.Client` to keep `MaxIdleConnsPerHost` <= 2, so above ~1000 req/s nearly every request dials a new TCP connection. Measured live at 3000 req/s, each client pod exhausted its 28,232-port ephemeral pool within ~20s (TIME_WAIT flat at 27.7k on the generator's pod, 56.4k on `frontend`'s two destinations) and the whole path collapsed. Raising the idle limit alone fixes that but breaks AD-3's purpose: after scaling `frontend` 1->3 under load, per-pod rates were 555/408/239 req/s instead of 368/448/387, because long-lived connections pin to the original pod (SPEC.md CAP-8).

**Approach:** Keep AD-3's purpose and replace its mechanism. The generator's client (`workloadgen`) and `frontend`'s downstream client reuse connections from an idle pool sized to concurrency, but retire every connection once its age reaches a 5s lifetime, so new pods are reached within seconds without a dial per request. The shared logic lives in one new internal package, and AD-3's Rule in the architecture spine gets a dated amendment.

## Boundaries & Constraints

**Always:**
- AD-3's purpose is binding: after a scale event, new pods receive traffic within the 5s lifetime window.
- Connection lifetime is 5s in production; IdleConnTimeout stays 5s; MaxIdleConns is unlimited; MaxIdleConnsPerHost is sized to concurrency (1000 for the generator, matching its in-flight cap; state and justify the `frontend` value).
- One implementation shared by both clients; the lifetime is overridable in tests.
- Never mutate the caller's `*http.Request`. A connection whose age is unknown (TLS, proxy, not created by this dialer) must never panic and simply falls back to idle-timeout recycling.
- A retiring connection completes its current request normally: no error, no retry, no duplicated request.

**Never:**
- Do not raise the idle limit without the lifetime bound.
- Do not tune the kernel, add HTTP/2, or touch `faultinject`'s fault-daemon client, `cmd/profile-runner`, `metricsquery`, `fireRequest` or Story 7's pacer.
- Do not edit AD-3's Binds/Prevents lines, only its Rule.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Sustained load | ~20 concurrent workers, 2000+ requests over ~3s, test lifetime 500ms | new connections <= 5% of requests, and >= elapsed/lifetime (recycling really happens) | No error expected |
| Age bound | same, server tracks each connection's dial time | no connection serves a request that starts later than lifetime + tolerance after it was dialed | No error expected |
| Reuse inside window | two back-to-back requests, well inside lifetime and idle timeout | same connection reused, one dial | No error expected |
| Idle expiry | pause longer than IdleConnTimeout | next request dials a fresh connection | No error expected |
| Retire under a POST | POST on a connection past its lifetime | request completes once; server sees exactly one; connection not reused | No error expected |
| Caller's request | any request | caller's `*http.Request` unchanged (`Close` stays false) | No error expected |
| Unknown-age connection | connection not produced by this dialer | no panic; request succeeds | Falls back to idle timeout |
| Server closes first | server answers `Connection: close` | normal handling, no extra dial or error | No error expected |

</intent-contract>

## Code Map

- `Benchmark/internal/controlplane/workloadgen/workloadgen.go` -- `New()` (~178-190) clones `http.DefaultTransport`, sets `MaxIdleConnsPerHost = 2` and `IdleConnTimeout = 5s`; its doc comment (~163-172) describes the old AD-3 rule. Replace with the shared client; keep `requestTimeout` as the client `Timeout`.
- `Benchmark/cmd/frontend/main.go` -- `newDownstreamClient()` (~99-111), same two settings and doc comment. Replace with the shared client; keep `requestTimeout`.
- `Benchmark/internal/httpclient/` (new) -- the shared implementation and its tests. Sibling of `internal/httpserver`, `internal/metricsmw`, `internal/startup`.
- `Benchmark/internal/controlplane/workloadgen/workloadgen_test.go` -- `TestNew_ConfiguresAD3ConnectionRecycling` (~487) asserts `MaxIdleConnsPerHost == 2` and `IdleConnTimeout == 5s`, and `TestGenerator_DialsFreshConnectionAfterIdleTimeout` (~507-560) white-boxes `g.client.Transport.(*http.Transport)`. Both pin the OLD rule; update them to the new contract, keeping their intent (reuse inside the window, fresh dial after idle expiry). The shared transport must expose its underlying `*http.Transport` so the white-box override of `IdleConnTimeout`/`DialContext` still works.
- `Benchmark/cmd/frontend/main_test.go` -- only calls `newDownstreamClient()`; should keep passing unchanged.
- `_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md` -- AD-3 (~62-67): amend only the Rule line and add a dated amendment; existing amendments there are dated (`Scale-down (2026-09-16)`).
- Recommended mechanism (an equivalent meeting the matrix is acceptable): wrap `DialContext` so each connection carries its birth time; wrap the `RoundTripper` to clone the request and attach an `httptrace.ClientTrace{GotConn}` that sets `Close` on the clone when the connection's age >= lifetime, so the transport retires it after that response.

## Tasks & Acceptance

**Execution:**
- `Benchmark/internal/httpclient/httpclient_test.go` -- write first and confirm it fails on the current code: sustained-load dial ratio, age bound, reuse, idle expiry, POST retire, unmutated request, unknown-age connection, server-closes-first -- proves the matrix is observable before the fix
- `Benchmark/internal/httpclient/httpclient.go` -- shared client with lifetime + idle-timeout + pool-size configuration and an exposed underlying `*http.Transport` -- one implementation for both hops
- `Benchmark/internal/controlplane/workloadgen/workloadgen.go` -- `New()` uses the shared client; update the doc comment -- generator hop
- `Benchmark/cmd/frontend/main.go` -- `newDownstreamClient()` uses the shared client; update the doc comment -- frontend hop
- `Benchmark/internal/controlplane/workloadgen/workloadgen_test.go` -- update the two AD-3 tests to the new contract -- they pin the rule being replaced
- `ARCHITECTURE-SPINE.md` -- dated AD-3 amendment: purpose unchanged; Rule becomes lifetime <= 5s plus IdleConnTimeout <= 5s with an idle pool sized to concurrency; note the measured reason -- the rule is the documented cause of the collapse

**Acceptance Criteria:**
- Given both clients, when constructed, then each uses the shared implementation with lifetime 5s, IdleConnTimeout 5s and `MaxIdleConnsPerHost` above 2
- Given a sustained-load test, when it ends, then dials are <= 5% of requests and no connection outlived lifetime + tolerance
- Given `go test -race` on `workloadgen`, `cmd/frontend` and `internal/httpclient`, when run, then all pass, including every pre-existing test
- Given AD-3, when read, then its Rule reflects the lifetime mechanism and its Binds/Prevents lines are untouched
- Given a live cluster running this build (verified manually after the run, not by the build itself), when 3000 req/s is held for 60s, then achieved is at least 95% of target with `frontend` offered = served, and after scaling `frontend` 1->3 under load the per-pod request rates stay within roughly 1.3x of each other

## Spec Change Log

### 2026-09-22 -- deviations from the contract found while implementing (intent-contract text left unedited; it is read-only)
- **Age bound is `lifetime + IdleConnTimeout + tolerance`, not `lifetime + tolerance`; production `IdleConnTimeout` is 1s, not 5s.** The contract's Always ("IdleConnTimeout stays 5s") and matrix row ("no connection serves a request that starts later than lifetime + tolerance") cannot both hold without a request failing. A connection is checked against its lifetime only when a request picks it, so one that sat idle in the pool past its lifetime can carry one more request. Measured: the age-bound assertion failed in 14 of 25 non-race runs (a connection serving a request at ~1.0s against a 0.5s lifetime), consistently, and the subagent's `-race`-only verification hid it. Closing such a connection at pick time made it pass but failed real requests (`write ... use of closed network connection`, ~1 in 20k under contention); a periodic `CloseIdleConnections()` sweep also failed one (`http: CloseIdleConnections called`, 1 in 164k). Every forced eviction races with a request; only the transport's own idle timer is race-free. So the achievable bound is `lifetime + IdleConnTimeout`, and a short idle timeout (1s, still within AD-3's "<= 5s") makes it about 6s in production. Under sustained load a pooled connection is idle for microseconds, so the short timeout costs nothing. The sustained-load test asserts the amended bound; the amended AD-3 Rule states it.
- **Mechanism: requests with a body are marked with a `Connection: close` header on a private header copy, not `Request.Close`.** The transport snapshots the request (setupRewindBody) before the connection is chosen, so setting `Close` from the GotConn hook is silently ignored for any request with a body, including frontend's POST to checkout. Verified by the subagent (POST retirement test fails with `Close`).
- **Production lifetime is 1s, not 5s, and the contract's live "per-pod within ~1.3x" expectation is a measured trade-off, not met.** Live 1->3 `frontend` scale at 1200 req/s, per-pod requests/s over a 15s window taken 20s after the scale: lifetime 5s gave 325/495/382, 558/407/236 and 742/108/351 (max/min 1.52, 2.36, 6.9); lifetime 1s gave 374/453/375, 241/400/561 and 468/319/415 (1.21, 2.33, 1.47). The old rule (idle pool of 2) gave 368/448/387 (1.22) and a raised idle limit with no lifetime gave 555/408/239 with a pod near zero in an earlier run. The cause is statistical, not a defect: a steady load needs few connections (~6 at 1200 req/s), each pinned to one pod until retired, so which pod each lands on is random, and a 15s window averages only 15 (1s) or 3 (5s) rotations. Roughly +-5% noise per pod at 1s puts typical max/min around 1.3-1.5 with tails past 2; reliably under 1.3 would need a lifetime near 0.2s, spending dial rate against the ~470/s a pod can sustain (about 150/s at 6000 req/s). 1s is within AD-3's <= 5s, cuts the worst observed spread by ~3x, tightens the bound to about 2s (lifetime + idle), and costs ~6-30 dials/s. Over longer windows the spread averages out (60 rotations in a minute). Every pod receives substantial traffic within seconds of a scale, which is AD-3's purpose; even-ness within 1.3x over 15s is not guaranteed.
- **KEEP:** the mark-for-close design (zero request errors across 160k+ requests per run, 48 runs under parallel contention), the exposed `Base *http.Transport`, `resp.Request` set back to the caller's request, a `ForceAttemptHTTP2 = false`, the per-shape server in the sustained test (a shared server lets the retiring kind mask the broken one), and a passing test for each of the 8 matrix rows.

## Review Triage Log

### 2026-09-22 — Review pass
- verdicts: 36 findings — high 0, medium 6, low 30, false 0, maybe-false 0
- findings:
  - `[low]` `[patch]` BH1: 1s IdleConnTimeout contradicts artifacts that still say 5s — verified; updated the two test comments, `epic-2-context.md`, `epic-5-context.md`, `epics.md`, SPEC.md CAP-8's success text and Story 8's dispatch note in `stories.yaml` (via a memlog decision). This story spec's own AC/Always are frozen; the deviation is in its Spec Change Log.
  - `[low]` `[patch]` BH2: AD-3's "Scale-down" bullet still said "≤5s idle window" — verified; restated as lifetime + IdleConnTimeout (≤6s).
  - `[low]` `[patch]` BH3: AD-3's Rule says "every http.Client" but the amendment exempts low-rate clients — verified; the Rule is scoped to the two high-rate hops. The exempted clients already violated the old rule (default 90s idle), so that gap is pre-existing.
  - `[low]` `[patch]` BH4: a TLS or proxied connection is not an `*ageConn`, so its lifetime is never enforced — verified from the hook; every hop here is plain `http://` to a Service. Documented in `RoundTrip`'s doc; no TLS test added because no TLS hop exists.
  - `[medium]` `[patch]` BH5: the doc says a peer that ignores `Connection: close` is "still bounded until IdleConnTimeout evicts it" — false under sustained load (a busy connection is never idle). Comment corrected. A client-side close after the response was rejected as a fix: closing after the transport may have re-pooled the connection is the same race that failed requests earlier in this build.
  - `[low]` `[reject]` BH6: the retire mark persists across a transport-internal retry — real, but the cost is one extra dial and only after a stale-connection retry; the fix needs mark bookkeeping around a shared header map for negligible benefit.
  - `[low]` `[defer]` BH7: frontend's pool size (1000) duplicates the generator's in-flight cap and its test is tautological — real, but frontend cannot derive it from `workloadgen` without coupling; recorded under `deferred`.
  - `[medium]` `[patch]` BH8: the scale-event property (AD-3's whole purpose) had no automated test — verified; added `TestScaleUpReachesNewBackendWithinLifetime` (per-connection TCP balancer, backend added mid-load) with a negative control (no lifetime bound → new backend starved). Sabotage (never retire) fails it.
  - `[low]` `[patch]` BH9: the sustained-load test is timing-based — partly; added a `-short` skip. Not otherwise changed: 0 failures in 20 solo and 32 parallel-contention runs after the design fix (it failed 14/25 before it).
  - `[low]` `[reject]` BH10: port-budget arithmetic missing from the docs — documentation only; the live 3000 req/s check measures which side accumulates TIME_WAIT and how much.
  - `[low]` `[patch]` BH11: the "HTTP/1.1 only" claim overstates `ForceAttemptHTTP2 = false` — comment narrowed (plain http is always HTTP/1.1; the setting stops an https target negotiating h2).
  - `[low]` `[reject]` BH12: no observability counters for dials/retirements — a new public surface; a regression shows in the per-pod rate check and socket sampling used in the live verification.
  - `[low]` `[reject]` BH13: story record inconsistencies (status, empty triage log, Design Notes still describe `Close` for all requests) — the fix edits this build's spec; the deviation is recorded in the Spec Change Log and the status is this pass.
  - `[low]` `[patch]` BH14: smaller cleanups — removed the dead nil-`DialContext` fallback and its untested magic numbers, and added the ≤1s bound to `epics.md`; the redundant `> 5s` assertion and ragged comment wraps were left (cosmetic).
  - `[medium]` `[patch]` EC1: a peer that ignores or strips `Connection: close` keeps a busy connection alive indefinitely — same root cause and fix as BH5; the topology has no proxy or sidecar.
  - `[low]` `[reject]` EC2: the retire mark is sticky across internal retries — same as BH6.
  - `[low]` `[patch]` EC3: a hand-built request with a body and a nil `Header` silently skipped retirement — verified in the hook; a header map is now always created. `TestNilHeaderRequestWithBodyIsStillRetired` fails without it.
  - `[low]` `[patch]` EC4: TLS/proxy connections never retired — same as BH4.
  - `[low]` `[defer]` EC5: the clone of `http.DefaultTransport` inherits `Proxy` from the environment — pre-existing (the two replaced clients did the same); recorded under `deferred`.
  - `[low]` `[patch]` EC6: the sustained-load request floor can fail on a slow machine — same as BH9.
  - `[low]` `[reject]` EC7: the generator's pool is sized when `New` runs, so a later `maxInFlightRequests` override does not resize it — only white-box tests override it; production never changes it.
  - `[medium]` `[patch]` EC8: `epic-2-context.md` and `epic-5-context.md` still instruct the withdrawn ≤2 rule, which would re-cause the collapse for a future story — verified; both updated (AGENTS.md's directing-artifact pitfall).
  - `[low]` `[patch]` EC9: two test comments state a 5s production IdleConnTimeout — corrected.
  - `[low]` `[reject]` EC10: the acceptance criterion says IdleConnTimeout 5s — the fix edits this build's frozen contract; logged in the Spec Change Log.
  - `[low]` `[reject]` EC11: the age-bound test asserts lifetime + idle + tolerance, not the contract's lifetime + tolerance — the contract's bound is not achievable without failing requests (measured); logged in the Spec Change Log, and SPEC.md CAP-8 now states the achievable bound.
  - `[low]` `[patch]` EC12: the Rule conflicts with the amendment's exemption — same as BH3.
  - `[medium]` `[patch]` EC13: the "still bounded" comment is false for POST through a header-stripping proxy — same as BH5.
  - `[low]` `[patch]` VG1: stale IdleConnTimeout comments in `workloadgen_test.go` — same as EC9.
  - `[low]` `[reject]` VG2: the story's Always and first AC still say 5s — same as EC10.
  - `[low]` `[reject]` VG3: the retire mark may persist across a retry — same as BH6.
  - `[low]` `[patch]` VG4: the age-bound assertion is timing-based — same as BH9.
  - `[low]` `[reject]` IA1: the live-cluster expectations (no port exhaustion at 3000 req/s for 60s, even per-pod spread after a scale) are not exercised by the diff — by design, the spec lists them as manual checks; to be run after this pass.
  - `[low]` `[reject]` IA2: the consumer tests assert configuration fields rather than driving traffic — behavior is covered where it lives, in `internal/httpclient` and by the existing `TestGenerator_DialsFreshConnectionAfterIdleTimeout`.
  - `[low]` `[patch]` IA3: SPEC.md's CAP-8 age bound was not amended — SPEC.md updated through a memlog decision.
  - `[medium]` `[patch]` IA4: AD-3's purpose (reaching new pods) is only proxied by connection age — same as BH8; the new balancer test observes it directly.
  - `[low]` `[defer]` IA5: the frontend pool size is coupled to the generator cap only by a comment — same as BH7.

## Design Notes

Why lifetime and not idle count: Kubernetes balances per connection, so the property that matters is how long a connection lives, not how many sit idle. A short idle pool forces a dial on nearly every request under load (measured: ports exhausted in ~20s at 3000 req/s); a large pool with no lifetime pins traffic to old pods. Lifetime alone gives both: churn falls to about concurrency/lifetime dials per second, and every connection is replaced within its lifetime (shipped at 1s; AD-3's ceiling is 5s).

Retirement rule, per request: `if age(conn) >= lifetime { clone.Close = true }`. `Close` makes the transport drop the connection after the response, so a busy connection is retired as soon as its next request finishes, and an idle one expires via IdleConnTimeout.

## Verification

**Commands:**
- `cd Benchmark && go build ./... && go vet ./... && gofmt -l .` -- expected: clean
- `go test -race ./internal/httpclient/... ./internal/controlplane/workloadgen/... ./cmd/frontend/... -count=1` -- expected: all pass
- `go test ./... -count=1` -- expected: all pass except `TestRunServeWith_MetricsAndResourceUsageRoutesReachDistinctHandlers` while a live benchmark is the kube context (known, in deferred-work)

**Manual checks (not part of the automated run):**
- Live kind cluster: rebuild and load the `control-plane` and `frontend` images, restart both, run 3000 req/s for 60s and expect achieved >= 95% of target, `frontend` offered = served, per-pod `TIME_WAIT` far below 28k.
- Then scale `frontend` 1->3 under load and expect per-pod request rates within roughly 1.3x of each other (baseline with the old rule measured 368/448/387).

## Auto Run Result

Status: done

**Summary.** The generator's client and `frontend`'s downstream client now come from one shared package, `internal/httpclient`. Connections are pooled (per-host idle pool of 1000, total unlimited) and retired once they reach their lifetime -- shipped at 1s, not the 5s this story's frozen contract above asked for; see the Spec Change Log -- so steady load reuses connections instead of dialing one per request, and traffic still reaches newly scaled pods. AD-3's Rule in the architecture spine was rewritten around lifetime with a dated amendment, and the artifacts that restated the old `MaxIdleConnsPerHost` <= 2 rule were updated.

**Files changed.**
- `Benchmark/internal/httpclient/httpclient.go` (new): the shared client and `Transport` (birth-stamped connections; retire-on-use; `Base` exposed).
- `Benchmark/internal/httpclient/httpclient_test.go` (new): one test per matrix row, plus a per-connection-balancer scale-up test with a control, a nil-Header test, and config/default tests.
- `Benchmark/internal/controlplane/workloadgen/workloadgen.go` and `_test.go`: `New()` uses the shared client; the two AD-3 tests updated to the new contract.
- `Benchmark/cmd/frontend/main.go` and `main_test.go`: `newDownstreamClient()` uses the shared client; a wiring test added.
- `ARCHITECTURE-SPINE.md` (AD-3), `epics.md`, `epic-2-context.md`, `epic-5-context.md`: the old rule replaced by the amended one.
- SPEC.md (CAP-8) and `stories.yaml` (Story 8) corrected for the achievable age bound, through a memlog decision.

**Review.** 36 findings from four layers: 6 medium, 30 low. 17 patched (the medium ones: a false "still bounded" claim, the missing scale-up test, stale directing artifacts), 2 deferred, the rest rejected with reasons in the triage log.

**Deviations from the contract (see the Spec Change Log).** The age bound is `lifetime + IdleConnTimeout + tolerance`, and production `IdleConnTimeout` is 1s rather than 5s: forced eviction of an idle pooled connection races with requests (close-at-pick failed about 1 request in 20k; a `CloseIdleConnections` sweep failed 1 in 164k), so only the transport's own idle timer is used. Requests with a body are retired through a `Connection: close` header because `Request.Close` is ignored once a body is present.

**Verification.** `go build`, `go vet`, `gofmt` clean. `go test -race` on `internal/httpclient`, `workloadgen` and `cmd/frontend` passes (twice); the httpclient package also passed 20 solo non-race runs and 32 runs under 8-way parallel contention with no failures (before the design fix its age-bound test failed 14 of 25 non-race runs, which `-race` alone had hidden). Each of the mechanism's guards is pinned by a test that fails when the guard is removed (never retire, `Close` for body requests, idle pool of 2, header-map aliasing, missing type check, ignored idle timeout, nil Header). Full `go test ./...` passes except `TestRunServeWith_MetricsAndResourceUsageRoutesReachDistinctHandlers`, which fails identically on untouched `development` while a live benchmark is the kube context (logged in deferred-work).

**Follow-up review recommended: true.** Three medium entries were patched (>= 2), and the specific unverified risk is the live network path: nothing automated observes ephemeral-port use or per-pod balancing on a real cluster at production parameters (1s lifetime as shipped, 1s idle timeout, pool of 1000). The spec's manual checks (3000 req/s for 60s with achieved >= 95%, TIME_WAIT far below 28k, then a 1->3 `frontend` scale with per-pod rates within ~1.3x) are still to be run. Patched counts by verdict: medium 3 entries, low 14.

**Live verification (run after the build, on a kind cluster with the rebuilt `control-plane` and `frontend` images).**
- Sustained load, lifetime 5s (first configuration), `frontend` at 1 replica: 62s at 3000 req/s, achieved 2996 (99.9%), `frontend` offered = served ~ 3000, 0 errors, p99 5ms, per-pod `TIME_WAIT` 79 -> ~350-390 (against 28k before), conntrack ~2k (against 100k+), host load <= 5.
- Final configuration, lifetime 1s: 62s at 3000 req/s achieved 3000 and 40s at 6000 req/s achieved 6000, both with 0 errors and p99 5ms; per-pod `TIME_WAIT` 140-240 at 3000 and 500-600 at 6000 (still climbing toward a steady state near dial rate x 60s, far below 28k). `frontend` read low in these two runs only because it was still at 3 replicas from the redistribution test (see the deferred Prometheus finding); the generator's own achieved rate is the authority there.
- Redistribution after a `frontend` 1->3 scale at 1200 req/s (per-pod req/s over a 15s window, 20s after the scale): 5s lifetime 325/495/382, 558/407/236, 742/108/351; 1s lifetime 374/453/375, 241/400/561, 468/319/415. The contract's "within ~1.3x" is not reliably met (medians 1.52 and 1.47); see the Spec Change Log for the measured trade-off. No pod is starved.

**Residual risks.** A peer or proxy that ignores `Connection: close` would keep a busy connection alive (not present in the current topology); HTTPS or proxied connections are not lifetime-bound; the timing-based sustained-load test could flake on a heavily loaded machine.
