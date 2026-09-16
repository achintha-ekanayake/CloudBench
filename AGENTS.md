<!-- bmad:context -->
<!-- Verified 2026-09-16 against <unstaged, pre-first-commit>. Managed by bmad-project-context; edits inside this block are replaced on refresh. Keep anything you want preserved outside the markers. -->

## CloudBench

A Standard, Evaluator, and Reference Benchmark for Kubernetes benchmark applications. The Reference Benchmark is Go; the project is in the planning/pre-implementation stage — no code exists yet. Planning artifacts (spec, architecture, epics) live under `_bmad-output/`; managed by the BMad Method — see `.claude/skills/bmad-help`.

## Policy

- Two permanent branches: `main` (production) and `development` (integration). Never commit directly to either — branch from `development`, merge back into it.
- Branch names: `<type>/<name>`, type is `feature`, `bugfix`, or `refactor` — no other prefixes.
- Merge `development` into `main` only when stable; that merge is what ships to production.
- Commit subject: `<type>: <what changed, plain language>`, type is `feat`, `refactor`, or `bugfix` — never `chore`.
- Commit subject is at most 200 characters.

## Where things are

- Spec: `_bmad-output/specs/spec-reference-benchmark/SPEC.md`
- Architecture spine: `_bmad-output/planning-artifacts/architecture/architecture-CloudBench-2026-09-15/ARCHITECTURE-SPINE.md`
- Epics and stories: `_bmad-output/planning-artifacts/epics.md`
- Standard and project docs: `docs/`
- Reference Benchmark component: `Benchmark/` (`README.md`, `ARCHITECTURE.md`)
- Evaluator component: `Evaluator/` — not started, deferred until the Reference Benchmark is complete
- bmad-loop orchestrator: `.bmad-loop/policy.toml`; run via `bmad-loop run`

## Running and verifying

- TODO: no `go.mod` exists yet. Once the Go module is initialized, verify and record the real build/test/lint invocations here — do not guess `go build ./...` / `go test ./...` as fact until confirmed against this repo's actual module layout.

<!-- /bmad:context -->
