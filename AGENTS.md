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
- bmad-loop orchestrator (optional, unattended alternative to running `bmad-build`/`bmad-build-auto` interactively per story): `.bmad-loop/policy.toml`; run via `bmad-loop run`

## Running and verifying

- From `Benchmark/` (the Go module root): `go build ./...`, `go vet ./...`, `gofmt -l .`, `go test ./...`.
- Run `go test -race` (at least on the touched packages) for any change involving goroutines, channels, or mutexes — this project's own history includes real bugs (a `WaitGroup`-reuse panic, a ticker panic on an unguarded duration) that only `-race` plus a targeted stress test caught.
- No CI exists (no `.github/workflows` or equivalent) — the above are not double-checked by anything; run them yourself before calling work done.
- `Benchmark/Makefile` builds and loads service images into a local kind/k3d cluster (`make build-images`, `make load-images-kind`/`load-images-k3d`) — needed before any live-cluster manual verification step (`helm upgrade --install`, `curl` the control-plane), not related to `go build`/`go test`.

## Known pitfalls

- Grep the whole codebase for "whoever implements Story X"-style markers/comments before closing a story, not just the files that story's own spec touches — a prior story's comment can point forward to a later story that never checks for it.
- Read architecture docs (`ARCHITECTURE-SPINE.md`, `epics.md`) directly before citing their current state in a new spec — do not rely on recollection from a prior story's summary of them.
- When a directing artifact (an epic-context file, a code comment) tells a later story to cover something, and that story correctly determines it's not required, update the directing artifact too — not just the story's own spec — so it stops asserting something false.
- When a new startup/request/concurrency pattern structurally resembles something a previous epic's retrospective already flagged, cross-reference that retro explicitly during the new story's own review.
- When a story's formal review pass gets skipped (session interruption, time pressure), flag the skip itself as a named risk in that story's own record, and prefer running the review retroactively before marking the story done — don't leave the gap for a future epic's retro to discover.
- Before changing a state-transition method's semantics (e.g. what `Start()` resets), check whether existing white-box tests depend on its current behavior — a change that seems more correct can silently multiply the test suite's runtime (this package's tests set a field before calling `Start()`, expecting `Start()` not to touch it; a "helpful" reset broke that and ~6x'd one package's test time before being caught and reversed).
- `bmad-retrospective`'s `git_evidence.py` commit-attribution tool never matches a commit for this project: it expects literal `sprint-status.yaml` slug ids (e.g. `4-1-instrument-domain-services-with-red-metrics`) as substrings of the commit subject, but this repo's commit subjects use `(Story N.M)` suffixes instead (e.g. "... (Story 4.1)"). Its `stories` field will come back empty every time — do commit-to-story attribution manually via the `(Story N.M)` suffix instead of trusting it.

<!-- /bmad:context -->
