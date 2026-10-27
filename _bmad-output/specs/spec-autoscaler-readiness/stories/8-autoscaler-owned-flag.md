---
title: 'Autoscaler-owned flag'
type: 'feature'
created: '2026-10-27'
status: 'done'
route: 'dispatch'
baseline_commit: '68cfc5b12764a684d1a87298dd41707e0e3b4714'
review_loop_iteration: 0
context:
  - '{project-root}/_bmad-output/specs/spec-autoscaler-readiness/SPEC.md'
  - '{project-root}/_bmad-output/implementation-artifacts/epic-8-context.md'
---

<frozen-after-approval reason="human-owned intent — do not modify unless human renegotiates">

## Intent

**Problem:** Nothing stops a stray `scale` during a run (SPEC.md CAP-5). An autoscaler under test is supposed to be the only writer of `replicas` while an episode is running, but `control-plane lifecycle scale` and `cmd/scaleout-recorder --scale-to` both patch replicas whenever asked — so an operator, a leftover script or a calibration tool can silently corrupt a run, and the resulting data looks like the autoscaler's own decision. Story 8.9's reset also needs a way to detect "a run is active", and this flag is it.

**Approach:** A cluster-stored marker that the CLI sets and clears, and one guard in the scale path that refuses while it is set, using AD-13's existing 409 envelope. The marker lives in its own ConfigMap in the benchmark's namespace, so it survives a control-plane restart and is inspectable with `kubectl`, and its state is reported by `lifecycle status` wherever status is already read.

**Decided at planning (2026-10-27), not open:**
- **The marker is a ConfigMap `cloudbench-autoscaler-owned` in `Namespace`**, present meaning owned and absent meaning not. It carries `setAt` (RFC3339 UTC) and an optional operator `note`. A ConfigMap rather than the lifecycle Lease, because the Lease is deliberately transient — created, taken over and released per operation, with a staleness window — and a durable flag stored there would expire on its own. `cloudbench-metadata` is the precedent for a ConfigMap holding cluster-side state this component reads.
- **The guard lives in `ScaleWith`**, after its cheap validations and **before** `AcquireLock`, so one check covers every caller of the scale path (the CLI and the recorder's `--scale-to`) and a refused scale never churns the Lease. `replicas` is therefore unchanged on refusal by construction: the guard precedes the patch.
- **Set and clear are CLI-only** (AD-2's `scale()` exception keeps this family off the HTTP surface), spelled as positional verbs — `control-plane lifecycle autoscaler-owned <set|clear|status>` — matching `lifecycle <install|deploy|status|teardown|scale>` and the module-wide convention of string flags only (no `flag.Bool` exists anywhere in this module).
- **Reading is not restricted.** The flag becomes a field on `StatusResult`, so it shows up in the CLI's `lifecycle status` and in the existing `/api/lifecycle/status` response. That is a flag's state, not a derived health classification, so AD-16 is untouched.
- **Both operations are idempotent:** setting while set succeeds and leaves the original `setAt` alone, clearing while clear succeeds. An operator scripting a run must not have to branch on current state.
- **The flag is not a transactional barrier.** A `scale` that has already passed the guard completes; the flag refuses scales that *start* after it is set. Making it a barrier would mean holding the lifecycle lock across the whole of someone else's operation, which is what the Lease already exists to prevent.

## Boundaries & Constraints

**Always:** The refusal is AD-13's envelope (`{"error":{"code":...,"message":...}}`) with HTTP status 409, matching the shape `NewLockHeldError` and `NewFaultAlreadyActiveError` already use, and the message names the flag and when it was set so an operator knows what to clear. With the flag clear, `scale` behaves exactly as today. The marker is read from the cluster on every guarded call, never cached in process, so a control-plane restart or a second client sees the same state. `scalableServices` and the 404/400 validations keep their current ordering and meaning.

**Never:** No new HTTP endpoint and no HTTP set/clear. No change to what `scale` does when the flag is clear, to the Lease, to the lock's semantics, or to `teardown`/`deploy`/`install` — CAP-5 scopes the refusal to `scale` alone. No `--force` override: a flag that can be bypassed by the same CLI that sets it protects nothing. No second spelling of the stage vocabulary, no health classification, no change to `internal/scaleout`'s behaviour (only a stale forward-looking comment and its placeholder error string are reconciled).

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|---|---|---|---|
| Set, not previously set | `lifecycle autoscaler-owned set` | ConfigMap created with `setAt`; command reports it is now owned | N/A |
| Set, already set | same, marker exists | Succeeds, original `setAt` preserved | Idempotent, no error |
| Clear, set | `lifecycle autoscaler-owned clear` | ConfigMap deleted; command reports it is no longer owned | N/A |
| Clear, not set | same, no marker | Succeeds, reports it was already clear | Idempotent, no error |
| Scale while set | `lifecycle scale --service catalog --replicas 3` | 409 `autoscaler_owned`, message naming the flag and its `setAt`; **replicas unchanged**; the Lease is never acquired | Guard precedes both lock and patch |
| Scale while clear | same | Behaves exactly as today | Unchanged |
| Recorder `--scale-to` while set | `scaleout-recorder --scale-to 2` | The run ends with the same 409 surfaced, as that flag's own documentation already promises | The recorder already handles a refused scale |
| Status | `lifecycle status`, either state | Reports whether the flag is set and, when set, since when | A marker read failure is reported, never silently reported as clear |
| Marker present but malformed | ConfigMap exists, `setAt` missing or unparseable | Still treated as **owned** (presence is the signal); status reports the flag set with an unknown timestamp | Fail safe: a corrupt marker must not read as permission to scale |

</frozen-after-approval>

## Code Map

- `Benchmark/internal/controlplane/k8sclient/scale.go` -- `ScaleWith` (`:65`) is the one seam every scale path goes through, including `Scale` (`:36`) and the recorder. Its existing order is validate `scalableServices` (404, `:66`) → validate `replicas` (400, `:69`) → `AcquireLock` (`:73`) → `patchReplicas` (`:95`). The guard goes between the validations and `AcquireLock`; `patchReplicas` is untouched.
- `Benchmark/internal/controlplane/k8sclient/errors.go` -- `LifecycleError{HTTPStatus, Code, Message}` (`:22`) with `MarshalJSON` rendering AD-13's envelope (`:36`). Copy the shape of `NewLockHeldError` (`:62`, 409 `lifecycle_operation_in_progress`) and `NewFaultAlreadyActiveError` (`:231`, 409 `fault_already_active`) for a new 409 `autoscaler_owned`.
- `Benchmark/internal/controlplane/k8sclient/metadata.go` -- `metadataConfigMapName`/`metadataConfigMapKey` (`:17`, `:22`) and `LoadMetadata`'s `ConfigMaps(namespace).Get` (`:92`) are the pattern for naming and reading a ConfigMap here. That one is chart-installed; this story's is CLI-created, so it also needs create and delete.
- `Benchmark/internal/controlplane/k8sclient/lifecycle.go:17` -- `Namespace = "cloudbench"`, the namespace the marker lives in.
- `Benchmark/internal/controlplane/k8sclient/lock.go` -- read `LockName` (`:21`), the operation annotation (`:31`) and `leaseDurationFor` (`:81`) to see why the Lease is the wrong home for a durable flag: it is taken over when stale and released on completion.
- `Benchmark/internal/controlplane/k8sclient/status.go` -- `StatusResult{State, LockHeld, LockOperation, Components}` (`:74`) is what gains the flag; `StatusWith` (`:124`) is the testable seam and `currentLock` (`:187`) is the model for a small cluster read feeding one field.
- `Benchmark/cmd/control-plane/main.go` -- the CLI tree: `run` (`:139`), the `lifecycle` dispatch (`:162-177`) listing `install|deploy|status|teardown|scale`, and `lifecycle scale`'s own flag set (`:387-428`) as the model for a new subcommand. Usage strings at `:147` and `:162` enumerate the commands and must gain the new one.
- `Benchmark/cmd/scaleout-recorder/main.go:61` -- `--scale-to`'s help text says "Story 8.8's autoscaler-owned flag refuses a scale during a real autoscaler run, which is expected". Once this story lands, the forward reference is stale: reword to name the flag as shipped.
- `Benchmark/internal/scaleout/recorder_test.go:553-561`, `:1091-1098` -- a comment says "Once Story 8.8's autoscaler-owned flag exists, that reason is its 409 envelope" and the fixtures use a **placeholder** code `conflict`, which is not a code this project uses. Align both with the real `autoscaler_owned` envelope; these are fake errors feeding the recorder's own surfacing path, so no behaviour changes.
- `Benchmark/README.md:99` -- already documents `--scale-to` as if this flag exists. The CLI command itself needs documenting; there is no existing CLI command table, so follow the file's own section style.

## Tasks & Acceptance

**Execution:**
- [x] `internal/controlplane/k8sclient/autoscalerowned.go` -- the marker: ConfigMap name/keys, `SetAutoscalerOwned`, `ClearAutoscalerOwned`, and an `AutoscalerOwnership` read returning set/not-set plus `setAt`, each with a `*With(client)` seam so they are testable against a fake clientset. Presence is the signal; a malformed marker still reads as owned.
- [x] `internal/controlplane/k8sclient/errors.go` -- `NewAutoscalerOwnedError`: 409, code `autoscaler_owned`, message naming the flag and its `setAt` so the operator knows what to clear.
- [x] `internal/controlplane/k8sclient/scale.go` -- the guard in `ScaleWith`, after the 404/400 validations and before `AcquireLock`.
- [x] `internal/controlplane/k8sclient/status.go` -- `AutoscalerOwned` plus an optional `AutoscalerOwnedSince` on `StatusResult`, filled by `StatusWith` from one cluster read; a read failure surfaces as an error rather than a false clear.
- [x] `cmd/control-plane/main.go` -- `lifecycle autoscaler-owned <set|clear|status>` with `--kubeconfig` and an optional `--note`, plus both usage strings; and the flag's state in `lifecycle status`'s human output.
- [x] tests -- every I/O-matrix row against a fake clientset, including the idempotent set/clear pair, the 409's exact code and status, that a refused scale leaves replicas untouched **and** never acquires the Lease, and the malformed-marker fail-safe.
- [x] `cmd/scaleout-recorder/main.go` + `internal/scaleout/recorder_test.go` -- reconcile the stale "Story 8.8's ... flag" forward references and the placeholder `conflict` code with the shipped envelope.
- [x] `Benchmark/README.md` + `_bmad-output/implementation-artifacts/epic-8-context.md` -- document the command and record that CAP-5 is met, so Story 8.9 inherits how "a run is active" is detected.

**Acceptance Criteria:**
- Given the flag set, when `lifecycle scale` runs against any of the four services, then it fails with 409 `autoscaler_owned`, the Deployment's `replicas` is unchanged, and the lifecycle Lease was never created or taken over.
- Given the flag set and the control-plane process restarted (or a second client used), when the flag is read, then it is still set — the marker is cluster state, never process state.
- Given the flag clear, when `lifecycle scale` runs, then its behaviour and output are exactly what they are today.
- Given either state, when `lifecycle status` runs or `/api/lifecycle/status` is read, then the flag's state is reported, and when set it reports since when.
- Given `make verify` from `Benchmark/`, when run after this story, then it passes, with the new tests exercising the matrix.

## Implementation Notes

## Spec Change Log

## Review Triage Log

Round 1, 2026-10-27. One layer active (blind-hunter, context-free, over the
staged diff); the edge-case and verification-gap layers are not installed in
this project's render. Eleven findings filed, all eleven verified here before
any verdict. Nine real, two refuted or rejected. No `intent_gap` and no
`bad_spec`, so no loopback: `review_loop_iteration` stays 0.

- **high / patch — the chart's serve Role was never extended, breaking `/api/lifecycle/status` in-cluster.** Verified: `control-plane-serve-role.yaml` granted configmaps `get` with `resourceNames: ["cloudbench-metadata"]` only, while `StatusWith` now also reads `cloudbench-autoscaler-owned`. A denied get returns 403, which `apierrors.IsNotFound` does not match, so `ReadAutoscalerOwnershipWith` errors and `StatusWith` fails outright — the whole endpoint, not just the new field, and AC 4 unmet on a real cluster. Invisible to `make verify` because the fake clientset enforces no RBAC. Fixed: the marker added to that rule's `resourceNames` and to the Role's header comment, plus a `needs` row in `TestLoadEmbeddedChart_ControlPlaneServeRBACWiring` — the test that exists precisely because a live deploy once crash-looped on the same omission. Confirmed the test fails without the grant and passes with it.
- **medium / patch — `SetAutoscalerOwnedWith` could report "already set" while the flag was in fact clear.** Verified by reading the path: on `AlreadyExists` it re-read, and a marker deleted between the Create and the Get (concurrent `clear`, or a teardown) made `ReadAutoscalerOwnershipWith` return `{}` with a nil error, so the function returned `(Owned:false, created:false, nil)` and the CLI printed "already set … left unchanged" while nothing denied a scale. A guard family failing open in the one direction it must not. Fixed: a not-owned re-read is now an error telling the operator to re-run `set`, with a reactor-based test.
- **low / patch — reported and stored timestamps disagreed in precision.** Verified: `time.Now().UTC()` was returned at nanosecond precision but stored via `Format(time.RFC3339)` at second precision, so the value `set` printed never equalled what any later read reported; the existing test papered over it with `.Truncate(time.Second)`. Fixed at the source (`Truncate` before storing) and the test now asserts equality directly.
- **low / rejected — three separate renderings of the "unknown timestamp" phrase (`sinceText`, `NewAutoscalerOwnedError`'s `when`, `status()`'s switch).** Verified as real duplication, but all three strings are accurate and the harm is hypothetical future drift; the proposed fix is a new exported method on `AutoscalerOwnership`, i.e. public surface beyond a direct correction. Rejected under the low-severity rule rather than patched.
- **low / patch — a second `set --note` discarded the new note without showing the stored one.** Verified: the already-set branch printed only the timestamp, and the README's `set` row mentioned only the timestamp being preserved. Fixed: the branch now prints the stored note, labelled as coming from the call that set it, and the README row states that a second `set`'s `--note` is reported but not recorded.
- **low / deferred — the operator `note` never reaches `StatusResult`.** Verified: it is readable only via `autoscaler-owned status`, so the field identifying *which* run owns replicas is absent from `lifecycle status` and `/api/lifecycle/status`. Not a deviation — the frozen Decision scoped `StatusResult` to the flag plus `setAt` — and adding a third JSON field is response-contract surface the intent does not settle. Logged to `deferred-work.md` with the fix.
- **medium / patch — `lifecycle status`'s new output had no test.** Verified: `main_lifecycle_test.go` covered dispatch and flag validation only, leaving the three-branch switch untested, including the corrupt-marker line — the only place the CLI renders a malformed marker for an operator. Fixed: extracted the pure `autoscalerOwnedStatusLine` and table-tested all three branches, asserting no zero time leaks into the unknown case.
- **low / patch — `autoscalerOwned`'s `default:` arm silently meant "status".** Verified: the verb allowlist lives in the caller, so a fourth verb added there would have executed `status` instead of failing. Fixed: an explicit `case "status":` and a `default:` that errors on an unexpected verb.
- **medium / patch — the README claimed more than the flag guards, and review F15 was not carried into any shipped artifact.** Verified at `reviews/review-adversarial-2026-10-26.md:667` ("Story 8.8's flag does not catch this: it guards `scale`, not a chart-driven rollout"), against a new README section reading "every path that scales a domain service is refused". The *behaviour* is per spec (CAP-5 scopes the refusal to `scale`; `teardown` deliberately untouched) — only the documentation overstated it. Fixed: the README sentence narrowed to callers of `scale`, a "What the flag does not cover" paragraph added naming deploy/`helm upgrade` and teardown, the same boundary recorded in `scale.go`'s guard comment and in `epic-8-context.md` for Stories 8.9 and 8.12. Directly the AGENTS.md pitfall about cross-referencing a prior review's flags.
- **medium / deferred — Story 8.9 has no stated way to scale while the flag is set.** Verified against the frozen Decisions: the guard covers every caller of `ScaleWith`, there is no `--force`, and 8.9's reset itself scales, so its only route is clear → scale → re-set, which resets `setAt` and drops the note. A human decision for 8.9's planning gate, not an implementation defect here. Logged to `deferred-work.md`.
- **low / deferred — `clientForKubeconfig` is the sixth copy of `LoadConfig` + `NewClient`.** Verified by grep: six call sites, five pre-dating this story. The helper's comment scopes its claim to "in this file" and is accurate as written, so nothing shipped is wrong; consolidating would edit five unrelated files. Pre-existing, logged to `deferred-work.md`.
- **medium / patch — Story 5's spec still pointed forward at Story 8.8 as unbuilt.** Verified at lines 25, 45, 57 and its 2026-10-27 amendment, which rested on "Story 8.8 does not exist yet" — now false. Fixed: all four updated to name the shipped flag and its `autoscaler_owned` envelope, with the amendment recording what actually landed afterwards. The AGENTS.md pitfalls about forward-pointing markers and about updating a directing artifact that asserts something false.
- **low / patch — the wrapped errors named the ConfigMap but not the namespace.** Verified against `NewAutoscalerOwnedError`, which names both. Fixed: all three now name the namespace, and the `set` path points at `lifecycle install` so a `set` run before install says what to do.

## Design Notes

**Why the guard sits below the CLI rather than in it.** `cmd/scaleout-recorder --scale-to` reaches the same `ScaleWith`, and its own help text already promises the flag will refuse it. A guard written in the CLI command would leave that second caller unguarded while every document claimed otherwise — and Story 8.9's reset, which also scales, would need a third copy.

**Why presence is the signal and a corrupt marker still means owned.** The flag's only job is to deny; the failure that matters is a run whose replicas were written by something other than the autoscaler. A marker whose body cannot be parsed is evidence that someone set it, so reading it as "not owned" would turn a corrupt file into permission to scale. The timestamp is for the operator's benefit, not the guard's.

## Verification

**Commands:**
- `cd Benchmark && make verify` -- expected: pass, including the new tests.
- `cd Benchmark && go test ./internal/controlplane/k8sclient/ -run 'Scale|AutoscalerOwned|Status'` -- expected: pass.

**Manual checks (live cluster available):**
- `control-plane lifecycle autoscaler-owned set`, then `kubectl -n cloudbench get configmap cloudbench-autoscaler-owned`, then `control-plane lifecycle scale --service catalog --replicas 2` -- expected: 409 `autoscaler_owned`, and `kubectl -n cloudbench get deployment catalog` shows the replica count unchanged.
- `control-plane lifecycle status` in both states; then `clear` and scale again -- expected: the flag reported both ways, and the scale succeeds once clear.
