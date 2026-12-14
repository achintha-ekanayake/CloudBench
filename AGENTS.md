<!-- bmad:context -->
<!-- Verified 2026-09-18 against 5b7d5be. Managed by bmad-project-context; edits inside this block are replaced on refresh. Keep anything you want preserved outside the markers. -->

## CloudBench

A Standard, Evaluator, and Reference Benchmark for Kubernetes benchmark applications. The Reference Benchmark (Go, module `cloudbench`) implements all 6 epics (Lifecycle, Metadata, Metrics, Workload, Fault) — Epic 6 (Fault) merged 2026-09-19; the Evaluator component has not been started. Planning artifacts (spec, architecture, epics) live under `_bmad-output/`; managed by the BMad Method — see `.claude/skills/bmad-help`.

## Policy

- Two permanent branches: `main` (production) and `development` (integration). Code changes always go through a `feature/<name>` branch merged into `development` — never commit code directly to either. Small doc/tracking-only commits (`sprint-status.yaml`, retrospective docs, story-done markers) may commit directly to `development`.
- Branch names: `<type>/<name>`, type is `feature`, `bugfix`, or `refactor` — no other prefixes.
- Merge `development` into `main` only when stable; that merge is what ships to production.
- Commit subject: `<type>: <what changed, plain language>` — type is `feat`, `docs`, `fix`, or `test` (matches this repo's actual history; `refactor`/`bugfix`/`chore` are not used — use `fix`, not `bugfix`).
- Commit subject is at most 200 characters.

## Where things are

- Spec: `_bmad-output/specs/spec-reference-benchmark/SPEC.md`
- Architecture spine: `_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md`
- Epics and stories: `_bmad-output/planning-artifacts/epics.md`
- Standard and project docs: `docs/`
- Reference Benchmark component: `Benchmark/` (`README.md`, `ARCHITECTURE.md`)
- Sprint tracking, story specs, and epic retrospectives: `_bmad-output/implementation-artifacts/` (`sprint-status.yaml` is the current source of truth for what's done)
- Evaluator component: `Evaluator/` — not started, deferred until the Reference Benchmark is complete
- Calibration subjects: `Benchmark/calibration/` — Java, Node and Python ports of `catalog` (own Dockerfiles, built and kind/k3d-loaded by `make build-calibration-images` / `make load-calibration-images-kind`, AD-21 extended), outside the Go module and the chart's default install, with `README.md` holding the shared contract and `conformance.sh` checking one image against it (run the Go catalog first as the oracle)
- Section 6 discriminating probe (paper 1's figure F4): `Benchmark/probe/` — one declared load profile driven through `cmd/profile-runner` while `cmd/scaleout-recorder` records, under two warm-up presets with a Kubernetes HPA attached as an *instrument* (nothing ranks autoscalers; the locked definition stays at v3). `run-probe.sh` takes one arm × one repeat with every refusal, `analyse-probe.py` reports the three figures and refuses to pool incomparable arms, `render-f4.py` draws the figure (and its caption) from the matrix artifact and inherits the analyser's refusals, and `test_probe.py` plus `test_render_f4.py` are in `make verify` via `check-probe`. Read `probe/README.md` before quoting any figure from it — each of the three carries a stated limit, and only the Ready-to-warmed gap separates the arms. The rendered figure is `paper/figures/F4-discrimination.svg`: re-render it, never edit it, or `check-probe` fails.
- E1 conformance run (paper 1's table T1): `Benchmark/conformance/` -- all five interfaces exercised end to end on a live cluster. `run-e1.sh` records and judges nothing, `analyse-e1.py` judges and touches no cluster, `test_e1.py` is in `make verify` via `check-conformance`. A row with no positive evidence is UNPROVEN, not a pass. Read `conformance/README.md` before quoting T1: the Metrics row cannot be carried by offered and served *agreeing*, and the run refuses a set autoscaler-owned marker, an existing HPA, a stale served Metadata copy, or any restart on the request path.
- bmad-loop orchestrator (optional, unattended alternative to running `bmad-build`/`bmad-build-auto` interactively per story): `.bmad-loop/policy.toml`; run via `bmad-loop run`

## Running and verifying

- From `Benchmark/` (the Go module root): `make verify` is the gate — it runs `go build ./...`, `go vet ./...`, a `gofmt -l .` check that fails on any unformatted file, `go test ./...`, and three stdlib-`unittest` suites over the Python analysis tools that decide what may be quoted: `make check-calibration` (`calibration/` — which runs are measurements, and the ramps the shipped Helm presets carry), `make check-trace-replay` (`trace-replay/`), and `make check-probe` (`probe/` — which section 6 probe runs are measurements and whether the two arms were comparable). Each is skipped with a printed notice if `python3` is absent. The pieces are also separate targets (`make build`, `make vet`, `make fmt-check`, `make test`) if you only need one. Takes well under a minute from cold.
- Run `make test-race` (or `go test -race` on at least the touched packages) for any change involving goroutines, channels, or mutexes — this project's own history includes real bugs (a `WaitGroup`-reuse panic, a ticker panic on an unguarded duration) that only `-race` plus a targeted stress test caught.
- Never verify with `go test -short ./...`. Five tests skip under `-short`, and they include CAP-7's and CAP-8's only *lower-bound* throughput assertions — everything left asserts upper bounds only, so a regression back to the pre-Story-7.7 ~1000 req/s ticker ceiling passes a short run clean. `make test` never passes `-short`, which is the point of the target.
- No CI exists (no `.github/workflows` or equivalent) — `make verify` is the whole gate; run it yourself before calling work done.
- `Benchmark/Makefile` builds and loads service images into a local kind/k3d cluster (`make build-images`, `make load-images-kind`/`load-images-k3d`) — needed before any live-cluster manual verification step (`helm upgrade --install`, `curl` the control-plane), not related to `go build`/`go test`.

## Known pitfalls

- Grep the whole codebase for "whoever implements Story X"-style markers/comments before closing a story, not just the files that story's own spec touches — a prior story's comment can point forward to a later story that never checks for it.
- Read architecture docs (`ARCHITECTURE-SPINE.md`, `epics.md`) directly before citing their current state in a new spec — do not rely on recollection from a prior story's summary of them.
- When a directing artifact (an epic-context file, a code comment) tells a later story to cover something, and that story correctly determines it's not required, update the directing artifact too — not just the story's own spec — so it stops asserting something false.
- When a new startup/request/concurrency pattern structurally resembles something a previous epic's retrospective already flagged, cross-reference that retro explicitly during the new story's own review.
- When a story's formal review pass gets skipped (session interruption, time pressure), flag the skip itself as a named risk in that story's own record, and prefer running the review retroactively before marking the story done — don't leave the gap for a future epic's retro to discover.
- Before changing a state-transition method's semantics (e.g. what `Start()` resets), check whether existing white-box tests depend on its current behavior — a change that seems more correct can silently multiply the test suite's runtime (this package's tests set a field before calling `Start()`, expecting `Start()` not to touch it; a "helpful" reset broke that and ~6x'd one package's test time before being caught and reversed).
- `bmad-retrospective`'s `git_evidence.py` does attribute commits for this project — this entry used to say it never matches, and three retros carried that wrong conclusion forward. The tool matches whatever ids you pass as a word-boundary regex over the commit subject, so pass `Story N`-style ids (`--stories "Story 1,Story 2,..."`), not `sprint-status.yaml` slugs like `4-1-instrument-domain-services-with-red-metrics`; this repo's subjects carry `(Story N, spec-<slug>)` or `(Story N.M)`. Re-measured over epic 7 (`ca8385c..1137163`): **17 of 25** non-merge commits attributed, which is every commit that names a story at all — the remaining 8 name only a PR number (`... (PR #4 code-review)`) and cannot be attributed from the subject by any id. Two real caveats: `\bStory 4\b` also matches inside `Story 4.2`, so an epic-7 query falsely claimed `7d69c0f`, a commit about Epic 4's Story 4.2 — check multi-epic ranges by hand; and `merges_measured` came back 10 against a `merge_count` of 11, so one merge goes unmeasured. (The epic-7 retrospective's own A11 reports 20 of 25; that number did not reproduce.)

<!-- /bmad:context -->
