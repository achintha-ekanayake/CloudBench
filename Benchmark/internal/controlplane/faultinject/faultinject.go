// Package faultinject implements Fault's inject(target, fault_type) (Story
// 6.1), clear(target) (Story 6.2), and status(target) (Story 6.3), which
// reports whichever fault_type (if any) is currently recorded active for a
// target, scoped to only those recorded pods that still currently exist --
// never mutating activeFaults, never calling fault-daemon or pod-exec. Per
// AD-5/AD-14/AD-18: latency/packet-loss/abort are applied by the fault-daemon
// DaemonSet (one pod per node) via a small HTTP call, reached by the
// control-plane's own Kubernetes API access -- fault-daemon itself never
// touches the Kubernetes API (AD-1). cpu-stress is the deliberate exception
// AD-5 describes separately: a native Kubernetes ephemeral container, added
// directly by the control-plane, with no fault-daemon involvement at all.
// clear(target) (spec-6-2) reverses whichever of these is currently recorded
// active for target: network faults via fault-daemon's existing /revert
// endpoint (built in 6.1 purely for InjectWith's own atomicity, reused here
// unchanged), cpu-stress via a new pod-exec seam that SIGKILLs the stray
// stress-ng process directly -- Kubernetes' own ephemeral-containers API has
// no remove/delete operation, so the ephemeral container object itself is
// never removed, only the process running inside it.
package faultinject

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"

	"cloudbench/internal/controlplane/k8sclient"
)

// The four fault_type values AD-14 recognizes -- inject's own signature is
// (target, fault_type) only, per the Standard/epics.md; magnitudes below
// are fixed named constants, not a parameter surface this story adds (the
// spec's Never section).
const (
	FaultLatency    = "latency"
	FaultPacketLoss = "packet-loss"
	FaultAbort      = "abort"
	FaultCPUStress  = "cpu-stress"
)

// validFaultTypes is AD-14's exact enum -- anything outside it is AD-13's
// 400 (invalid_fault_type), checked before target resolution (mirrors
// k8sclient.ScaleWith's own service_id-then-replicas validation order,
// applied here as target-identity-then-parameter).
var validFaultTypes = map[string]bool{
	FaultLatency:    true,
	FaultPacketLoss: true,
	FaultAbort:      true,
	FaultCPUStress:  true,
}

// networkFaultTypes are the three fault types fault-daemon applies via
// nsenter+tc/netem/iptables (AD-5). cpu-stress is deliberately excluded --
// see this package's own doc comment and spec-6-1's Design Notes for why it
// never reaches fault-daemon at all.
var networkFaultTypes = map[string]bool{
	FaultLatency:    true,
	FaultPacketLoss: true,
	FaultAbort:      true,
}

// Magnitudes are not this package's concern, and that is unchanged by the
// latency delay becoming configurable (AD-14,
// spec-observable-latency-fault): the request body still carries fault_type
// alone, and fault-daemon still owns translating a fault_type into the
// actual tc/netem argument (cmd/fault-daemon/main.go) -- it now reads its
// latency magnitude from --latency-delay, fed by the chart and bounded at
// render time, instead of from a constant compiled into it. Nothing on this
// side of the wire changed. packet-loss keeps its fixed magnitude there.
// cpuStressWorkers below is the exception, used directly here, since this
// package builds the ephemeral container's own command line.
const cpuStressWorkers = 2

// cpuStressImage is the ephemeral container's image for cpu-stress (AD-5):
// stress-ng's own maintainer-published image. Pinned to a specific
// published digest tag rather than "latest": the upstream ghcr.io/
// colinianking/stress-ng registry publishes only commit-hash tags (no
// semver releases), so a commit hash is the closest available equivalent
// to this project's other pinned-version convention (postgres:18.6,
// redis:8.10, ...). Verified against the package's own tag listing at
// implementation time -- retag here if a later story needs a newer build.
const cpuStressImage = "ghcr.io/colinianking/stress-ng:beac03bda58b2e9bacf0e2084f5795c5ed722a45"

// cpuStressContainerNamePrefix names the ephemeral container inject() adds
// for cpu-stress. Suffixed with a nanosecond timestamp (newCPUStressContainerName)
// so a retried inject() against a pod that already carries an earlier,
// permanently-un-removable ephemeral container (see addCPUStressContainer's
// own doc comment) never collides on name -- Kubernetes rejects an
// ephemeral container whose name duplicates an existing one on the same
// pod.
const cpuStressContainerNamePrefix = "cloudbench-fault-cpu-stress-"

// faultDaemonPort is the fixed port fault-daemon listens on (matches its
// own --addr default, cmd/fault-daemon/main.go's ":8090"). A package-level
// var, not a const, purely so this package's own tests can point it at an
// httptest.Server's ephemeral port instead of a live daemon pod (mirrors
// workloadgen's own white-box test-only field-write convention) --
// production code (InjectWith) never changes it.
var faultDaemonPort = 8090

// faultDaemonLabelSelector selects every fault-daemon pod across every
// node (deploy/helm/cloudbench-benchmark/templates/fault-daemon-
// daemonset.yaml's own app.kubernetes.io/name label) -- InjectWith further
// narrows this down to the one pod on a given target pod's own node.
const faultDaemonLabelSelector = "app.kubernetes.io/name=fault-daemon"

// faultDaemonHTTPClient is InjectWith's own dedicated client for calling
// fault-daemon pods, never http.DefaultClient unmodified (AD-3) -- though
// unlike workloadgen's long-lived generator client, this is a short, bounded
// call per pod, so a simple per-call timeout is enough; no connection-
// recycling tuning is needed for a client that only ever makes one or two
// requests per Inject call.
var faultDaemonHTTPClient = &http.Client{Timeout: 10 * time.Second}

// faultDaemonToken authenticates InjectWith's own calls to fault-daemon's
// /apply and /revert -- fault-daemon is privileged and hostPID, and a
// NetworkPolicy-only mitigation is unreliable on this project's actual
// kind/k3d target (kind's default CNI, kindnet, doesn't enforce
// NetworkPolicy at all), so a shared-secret bearer token is this pair's
// one CNI-independent control. Read once from FAULT_DAEMON_TOKEN, the same
// env var name fault-daemon itself reads (cmd/fault-daemon/main.go) --
// both sourced from the identical fault-daemon-token Secret
// (deploy/helm/cloudbench-benchmark/templates/fault-daemon-token-
// secret.yaml). A package-level var (not a const), mirroring
// faultDaemonPort's own test-only override convention.
var faultDaemonToken = os.Getenv("FAULT_DAEMON_TOKEN")

// activeFault is the recorded state for one target with an active fault:
// exactly the pod set inject() resolved at injection time, plus which
// fault_type is active. Kept in the package-level, mutex-protected
// activeFaults map below -- mirrors workloadgen.Generator's own in-memory,
// no-new-persistence-primitive state (the spec's Always section): lost on
// control-plane restart, the same accepted tradeoff Workload's own state
// already has.
type activeFault struct {
	FaultType string
	PodNames  []string
}

var (
	mu           sync.Mutex
	activeFaults = map[string]activeFault{}
)

// reserveTarget atomically claims target for faultType if (and only if) no
// fault is already recorded against it, returning false for AD-13's 409
// otherwise. Reserving before doing any real work (pod resolution,
// fault-daemon calls, ephemeral-container adds) closes the race two
// concurrent inject() calls against the same target would otherwise have
// against the same "not yet recorded" window.
func reserveTarget(target, faultType string) bool {
	mu.Lock()
	defer mu.Unlock()
	if _, exists := activeFaults[target]; exists {
		return false
	}
	activeFaults[target] = activeFault{FaultType: faultType}
	return true
}

// releaseTarget drops target's reservation/recording entirely -- used only
// by Inject's own failure paths, which always release the entry they
// themselves just reserved (never a concurrently-written one -- reserveTarget
// only returns true when nothing was previously recorded, so the deferred
// release in InjectWith always targets its own reservation).
func releaseTarget(target string) {
	mu.Lock()
	defer mu.Unlock()
	delete(activeFaults, target)
}

// releaseOutcome is releaseTargetIfUnchanged's own tristate result --
// "changed" is the only outcome ClearWith treats as a genuine conflict; the
// other two both mean the target's desired end state (nothing recorded) is
// already achieved (the spec's Always section, Review Triage Log round 2).
type releaseOutcome int

const (
	// releaseOutcomeReleased: the compare-and-delete matched expected and
	// deleted it -- this call itself just released the entry.
	releaseOutcomeReleased releaseOutcome = iota
	// releaseOutcomeAlreadyGone: no entry was present at all -- e.g. a
	// concurrent sibling Clear() call on the same target already released
	// it first. The caller's own desired end state (target cleared) is
	// already achieved, so this is treated as success too, not a conflict.
	releaseOutcomeAlreadyGone
	// releaseOutcomeChanged: an entry is present but no longer deep-equals
	// expected -- a genuine conflict (e.g. a concurrent InjectWith
	// finalized a real, different fault); never silently released.
	releaseOutcomeChanged
)

// releaseTargetIfUnchanged deletes target's activeFaults entry only if it
// still deep-equals expected -- ClearWith's own compare-and-delete release
// (the spec's Always section), used instead of releaseTarget's unconditional
// delete. This closes a race InjectWith's own reserveTarget/finalizeTarget
// split creates: reserveTarget writes a placeholder entry (empty PodNames)
// before the fault is actually applied, and finalizeTarget fills in the real
// pod set only once InjectWith finishes applying it. If ClearWith reads that
// placeholder at its own snapshot time, its pod loop does no reversal work
// (an empty PodNames set) and reports success -- an unconditional release at
// that point would delete whatever InjectWith has, by then, concurrently
// finalized in the map, silently untracking a real, still-active fault.
// Distinguishes "the entry is simply already gone" (releaseOutcomeAlreadyGone,
// e.g. a concurrent sibling Clear() on the same target already released it)
// from "the entry changed to something else" (releaseOutcomeChanged, a
// genuine conflict) -- only the latter is a conflict ClearWith must report,
// per the spec's Always section (round 2): "if the entry is simply already
// gone... treat that as success."
func releaseTargetIfUnchanged(target string, expected activeFault) releaseOutcome {
	mu.Lock()
	defer mu.Unlock()
	current, exists := activeFaults[target]
	if !exists {
		return releaseOutcomeAlreadyGone
	}
	if !activeFaultsEqual(current, expected) {
		return releaseOutcomeChanged
	}
	delete(activeFaults, target)
	return releaseOutcomeReleased
}

// activeFaultsEqual reports whether a and b record the identical fault_type
// and pod set (order-sensitive: both a and b are always built either from
// the same original PodNames slice or never mutated in place, so order only
// ever differs if the underlying fault itself genuinely changed).
func activeFaultsEqual(a, b activeFault) bool {
	if a.FaultType != b.FaultType || len(a.PodNames) != len(b.PodNames) {
		return false
	}
	for i := range a.PodNames {
		if a.PodNames[i] != b.PodNames[i] {
			return false
		}
	}
	return true
}

// ResetActiveFaultsForTest clears every recorded active fault. Test-only,
// despite living in a non-_test.go file: this package's own tests
// (faultinject_test.go's unexported resetActiveFaults) can reach
// activeFaults directly, but a different package's tests exercising this
// package's real wiring end-to-end -- e.g. cmd/control-plane/main_test.go's
// real-mux /api/fault/clear route tests -- have no other way to start from
// a clean map and so avoid implicitly depending on test execution order.
// Production code never calls this.
func ResetActiveFaultsForTest() {
	mu.Lock()
	defer mu.Unlock()
	activeFaults = map[string]activeFault{}
}

// finalizeTarget records target's real post-injection state: the exact pod
// set inject() applied the fault to (possibly empty, AD-18) plus the
// active fault_type.
func finalizeTarget(target, faultType string, podNames []string) {
	mu.Lock()
	defer mu.Unlock()
	activeFaults[target] = activeFault{FaultType: faultType, PodNames: podNames}
}

// Inject runs Fault's inject() end-to-end against a real cluster: it loads
// the kubeconfig and delegates everything else to InjectWith. getMetadata
// is the same already-loaded-Metadata accessor cmd/control-plane/main.go's
// runServeWith threads through every other handler (api.NewMetadataHandler
// and friends) -- inject() never reloads Metadata itself (AD-12), it only
// reads the same in-memory value.
func Inject(ctx context.Context, kubeconfigPath string, getMetadata func() (k8sclient.Metadata, bool), target, faultType string) error {
	metadata, ready := getMetadata()
	if !ready {
		// Unreachable in production today: api.NewInjectFaultHandler
		// already gates on the same getMetadata() being ready before ever
		// calling injector.Inject (see that handler's own doc comment) --
		// still returned as a proper AD-13 envelope, not a bare error,
		// for any future caller (e.g. a CLI parity command, mirroring
		// scale()'s dual CLI/HTTP invocation) that skips that gate.
		return k8sclient.NewFaultApplicationError("metadata not yet loaded")
	}

	cfg, err := k8sclient.LoadConfig(kubeconfigPath)
	if err != nil {
		return k8sclient.NewFaultApplicationError(err.Error())
	}
	client, err := k8sclient.NewClient(cfg)
	if err != nil {
		return k8sclient.NewFaultApplicationError(err.Error())
	}
	return InjectWith(ctx, client, metadata, target, faultType)
}

// InjectWith implements inject(target, fault_type)'s full decision logic,
// split out from Inject as a testable seam (mirrors ScaleWith/
// GetResourceUsageWith's own *With pattern): it takes the Kubernetes client
// (and the already-loaded Metadata) as plain values, so it's exercisable
// against a fake clientset, without a live/configured cluster.
//
// Order of checks mirrors ScaleWith's own target-identity-before-parameter
// convention: fault_type validity (AD-14's 400) is checked, then target
// validity (404, via the already-loaded Metadata's ServiceEntry.
// IsDomainService() -- Epic 4 retro's established mechanism, not a new
// hardcoded list), then the already-active check (AD-18's 409) -- each
// short-circuiting before any pod is ever touched.
//
// On success, it resolves every pod currently backing target
// (app.kubernetes.io/name=<target>, the existing chart-wide convention,
// reused from resourceusage.go) and records that exact pod set. A target
// backing zero pods succeeds trivially with an empty recorded set and no
// daemon/ephemeral-container calls (AD-18). If applying the fault fails
// partway across the recorded pod set, whatever was already applied is
// reversed before the AD-13 502 failure envelope is returned -- never a
// partial-success state (AD-18): see revertNetworkFaults' own doc comment
// for the one documented exception (cpu-stress's ephemeral containers,
// which Kubernetes itself provides no way to remove once added).
func InjectWith(ctx context.Context, client kubernetes.Interface, metadata k8sclient.Metadata, target, faultType string) error {
	if !validFaultTypes[faultType] {
		return k8sclient.NewInvalidFaultTypeError(faultType)
	}
	if !isDomainServiceTarget(metadata, target) {
		return k8sclient.NewUnknownFaultTargetError(target)
	}

	if !reserveTarget(target, faultType) {
		return k8sclient.NewFaultAlreadyActiveError(target)
	}
	succeeded := false
	defer func() {
		if !succeeded {
			releaseTarget(target)
		}
	}()

	pods, err := listTargetPods(ctx, client, target)
	if err != nil {
		return k8sclient.NewFaultApplicationError(fmt.Sprintf("list pods for %q: %v", target, err))
	}

	podNames := make([]string, 0, len(pods))
	for _, pod := range pods {
		podNames = append(podNames, pod.Name)
	}

	if len(pods) > 0 {
		if faultType == FaultCPUStress {
			if err := applyCPUStress(ctx, client, pods); err != nil {
				return err
			}
		} else {
			if err := applyNetworkFault(ctx, client, pods, faultType); err != nil {
				return err
			}
		}
	}

	finalizeTarget(target, faultType, podNames)
	succeeded = true
	return nil
}

// Clear runs Fault's clear(target) end-to-end against a real cluster: it
// loads the kubeconfig and delegates everything else to ClearWith -- mirrors
// Inject's own shape exactly (the spec's Always section: "ClearWith ...
// mirrors Inject/InjectWith's exact seam shape"). getMetadata is the same
// already-loaded-Metadata accessor Inject uses.
func Clear(ctx context.Context, kubeconfigPath string, getMetadata func() (k8sclient.Metadata, bool), target string) error {
	metadata, ready := getMetadata()
	if !ready {
		// Unreachable in production today, for the identical reason Inject's
		// own copy of this check is unreachable: api.NewClearFaultHandler
		// already gates on getMetadata() being ready before ever calling
		// clearer.Clear. Still returned as a proper AD-13 envelope for any
		// future caller that skips that gate.
		return k8sclient.NewFaultApplicationError("metadata not yet loaded")
	}

	cfg, err := k8sclient.LoadConfig(kubeconfigPath)
	if err != nil {
		return k8sclient.NewFaultApplicationError(err.Error())
	}
	client, err := k8sclient.NewClient(cfg)
	if err != nil {
		return k8sclient.NewFaultApplicationError(err.Error())
	}
	return ClearWith(ctx, client, metadata, target)
}

// ClearWith implements clear(target)'s full decision logic, split out from
// Clear as a testable seam -- mirrors InjectWith's own *With pattern.
//
// Target validity (404, via isDomainServiceTarget) is checked first, before
// activeFaults is ever consulted -- mirrors InjectWith's own
// target-identity-before-everything-else convention. A target with no
// active fault currently recorded is then a no-op success (the spec's Never
// section: clear(target) clears whatever activeFaults[target] currently
// records, nothing more) -- no daemon/exec call is made and activeFaults is
// left untouched.
//
// On success (including the "nothing recorded" no-op above), every pod in
// the recorded set is reversed: latency/packet-loss/abort via
// fault-daemon's existing /revert endpoint (re-deriving the same daemon-IP/
// container-id InjectWith's own applyNetworkFault derives at apply time --
// Clear never persists either across the inject()/clear() boundary),
// cpu-stress via a pod-exec SIGKILL to the stress-ng process specifically,
// found by scanning the shared PID namespace -- never PID 1 (execCommand,
// this file's own new seam; see clearCPUStress's own doc comment for why
// PID 1 is the wrong target here). A recorded pod that no longer exists
// (Pods(ns).Get -> NotFound) is silently skipped for that pod only --
// ClearWith still processes every remaining recorded pod (spec's Always
// section, AD-18). If reversal genuinely fails for a pod that still exists,
// ClearWith still attempts every remaining recorded pod before returning
// k8sclient.NewFaultApplicationError (502) -- and, unlike InjectWith's own
// failure path, activeFaults[target] is deliberately left untouched (not
// released) so a retried clear() is safe: every underlying reversal command
// this package or fault-daemon's own revertFault issues (tc qdisc del,
// exact-match iptables -D, exec-kill of an already-dead process) is
// idempotent (spec's Always section).
//
// The final release is a compare-and-delete (releaseTargetIfUnchanged), not
// an unconditional releaseTarget: ClearWith's own initial snapshot (fault,
// read once at the top) could be InjectWith's own placeholder entry
// (reserveTarget's empty-PodNames write, before finalizeTarget fills in the
// real pod set) -- in that case this function's pod loop above does no
// reversal work at all, and an unconditional release would delete whatever
// InjectWith has, by then, concurrently finalized in the map instead,
// silently untracking a real, still-active fault. Two distinct non-released
// outcomes are handled differently: if the map entry has changed to
// something *else* (releaseOutcomeChanged), ClearWith reports the same 502
// fault_application_failed a genuine reversal failure would, leaving the
// someone-else's, now-current entry alone; if the entry is simply already
// gone (releaseOutcomeAlreadyGone -- a concurrent sibling Clear() call on
// this same target already released it), that's treated as success, not a
// conflict, since the caller's own desired end state (target cleared) is
// already achieved (spec's Always section, round 2).
func ClearWith(ctx context.Context, client kubernetes.Interface, metadata k8sclient.Metadata, target string) error {
	if !isDomainServiceTarget(metadata, target) {
		return k8sclient.NewUnknownFaultTargetError(target)
	}

	mu.Lock()
	fault, exists := activeFaults[target]
	mu.Unlock()
	if !exists {
		return nil
	}

	var failures []string
	for _, podName := range fault.PodNames {
		pod, err := client.CoreV1().Pods(k8sclient.Namespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				// AD-18: a recorded pod that no longer exists is a silent
				// no-op for that pod only -- e.g. scaled down since
				// injection.
				continue
			}
			failures = append(failures, fmt.Sprintf("get pod %q: %v", podName, err))
			continue
		}

		if fault.FaultType == FaultCPUStress {
			if err := clearCPUStress(ctx, *pod); err != nil {
				failures = append(failures, err.Error())
			}
		} else {
			if err := clearNetworkFault(ctx, client, *pod, fault.FaultType); err != nil {
				failures = append(failures, err.Error())
			}
		}
	}

	if len(failures) > 0 {
		return k8sclient.NewFaultApplicationError(fmt.Sprintf("clear %q: %s", target, strings.Join(failures, "; ")))
	}

	switch releaseTargetIfUnchanged(target, fault) {
	case releaseOutcomeReleased, releaseOutcomeAlreadyGone:
		return nil
	default: // releaseOutcomeChanged
		return k8sclient.NewFaultApplicationError(fmt.Sprintf("clear %q: active-fault record changed during clear (likely a concurrent inject()); retry", target))
	}
}

// FaultStatus is status(target)'s own result shape: the recorded
// fault_type ("" if nothing is active) and PodNames scoped to only those
// recorded pods that still currently exist -- always a non-nil, initialized
// slice (never a bare nil), mirroring domainServiceNames's own documented
// reason (metrics.go): encoding/json renders a nil slice as "null", not
// "[]", which would contradict this spec's own pod_names:[] response
// convention for both the no-active-fault case and the "fault active, zero
// surviving pods" case.
type FaultStatus struct {
	FaultType string
	PodNames  []string
}

// Status runs Fault's status(target) end-to-end against a real cluster: it
// loads the kubeconfig and delegates everything else to StatusWith --
// mirrors Inject/Clear's own seam shape exactly. getMetadata is the same
// already-loaded-Metadata accessor Inject/Clear use.
func Status(ctx context.Context, kubeconfigPath string, getMetadata func() (k8sclient.Metadata, bool), target string) (FaultStatus, error) {
	metadata, ready := getMetadata()
	if !ready {
		// Unreachable in production today, for the identical reason
		// Inject's/Clear's own copy of this check is unreachable:
		// api.NewStatusFaultHandler already gates on getMetadata() being
		// ready before ever calling statuser.Status. Still returned as a
		// proper AD-13 envelope for any future caller that skips that gate.
		return FaultStatus{}, k8sclient.NewFaultApplicationError("metadata not yet loaded")
	}

	cfg, err := k8sclient.LoadConfig(kubeconfigPath)
	if err != nil {
		return FaultStatus{}, k8sclient.NewFaultApplicationError(err.Error())
	}
	client, err := k8sclient.NewClient(cfg)
	if err != nil {
		return FaultStatus{}, k8sclient.NewFaultApplicationError(err.Error())
	}
	return StatusWith(ctx, client, metadata, target)
}

// StatusWith implements status(target)'s full decision logic, split out
// from Status as a testable seam -- mirrors Clear/ClearWith's own *With
// pattern exactly.
//
// Target validity (404, via isDomainServiceTarget) is checked first, before
// activeFaults is ever consulted -- mirrors InjectWith/ClearWith's own
// target-identity-before-everything-else convention.
//
// No active fault recorded for target is reported as FaultStatus{} (empty
// FaultType, empty non-nil PodNames) with a nil error -- not an error,
// mirroring ClearWith's own no-op-success convention for the identical
// "nothing recorded" case.
//
// When a fault is active, the activeFaults[target] snapshot is read once
// under mu and released before any pod Get call (mirrors ClearWith's own
// read-then-release pattern) -- status() must never hold the lock during
// cluster calls. If the snapshot is InjectWith's own reserveTarget
// placeholder -- PodNames still nil, because finalizeTarget hasn't run yet
// -- StatusWith reports the same retryable 502 ClearWith's own
// releaseOutcomeChanged case reports for the identical race (epic-6 retro
// Finding A): finalizeTarget always writes a non-nil (possibly empty)
// PodNames slice, even for the zero-pod success case, so a nil PodNames
// value is an unambiguous "reserved, not yet finalized" signal, never a
// settled result. Without this check, a status() call landing in that
// narrow window would report the fault as active with pod_names:[] --
// indistinguishable from AD-18's genuine zero-pod-target success case.
// Each recorded pod name is then Get'd: a NotFound pod is
// silently excluded from the returned PodNames (never an error -- reuses
// ClearWith's identical per-pod NotFound-is-skip convention, AD-18); a
// genuine (non-NotFound) Get error is instead collected and the loop
// continues over the remaining recorded pods (mirrors ClearWith's own
// continue-and-accumulate-then-fail shape) rather than short-circuiting on
// the first failure. If any pod Get failed genuinely, StatusWith returns
// k8sclient.NewFaultApplicationError (502) after attempting every recorded
// pod -- the existing generic fault-application error, reused rather than a
// new error code.
//
// status() is read-only end to end: activeFaults is never mutated here (no
// finalizeTarget/releaseTarget/releaseTargetIfUnchanged call), and neither
// fault-daemon nor pod-exec is ever reached -- a recorded pod is only
// Get'd, never acted on.
func StatusWith(ctx context.Context, client kubernetes.Interface, metadata k8sclient.Metadata, target string) (FaultStatus, error) {
	if !isDomainServiceTarget(metadata, target) {
		return FaultStatus{}, k8sclient.NewUnknownFaultTargetError(target)
	}

	mu.Lock()
	fault, exists := activeFaults[target]
	mu.Unlock()
	if !exists {
		return FaultStatus{PodNames: make([]string, 0)}, nil
	}
	if fault.PodNames == nil {
		return FaultStatus{}, k8sclient.NewFaultApplicationError(fmt.Sprintf("status %q: fault injection in progress, retry", target))
	}

	podNames := make([]string, 0, len(fault.PodNames))
	var failures []string
	for _, podName := range fault.PodNames {
		if _, err := client.CoreV1().Pods(k8sclient.Namespace).Get(ctx, podName, metav1.GetOptions{}); err != nil {
			if apierrors.IsNotFound(err) {
				// AD-18: a recorded pod that no longer exists is silently
				// excluded for that pod only -- e.g. scaled down since
				// injection.
				continue
			}
			failures = append(failures, fmt.Sprintf("get pod %q: %v", podName, err))
			continue
		}
		podNames = append(podNames, podName)
	}

	if len(failures) > 0 {
		return FaultStatus{}, k8sclient.NewFaultApplicationError(fmt.Sprintf("status %q: %s", target, strings.Join(failures, "; ")))
	}

	return FaultStatus{FaultType: fault.FaultType, PodNames: podNames}, nil
}

// clearNetworkFault reverses faultType on a single still-existing pod via
// fault-daemon's /revert -- re-deriving the same daemon-IP/container-id
// InjectWith's own applyNetworkFault derives at apply time (podContainerID,
// findFaultDaemonPodIP): fault-daemon's /revert wire contract needs no
// state beyond container_id/fault_type, both fully re-derivable from a
// still-existing pod (spec's Always section, Design Notes).
func clearNetworkFault(ctx context.Context, client kubernetes.Interface, pod corev1.Pod, faultType string) error {
	containerID, err := podContainerID(pod)
	if err != nil {
		return fmt.Errorf("pod %q: %w", pod.Name, err)
	}
	daemonIP, err := findFaultDaemonPodIP(ctx, client, pod.Spec.NodeName)
	if err != nil {
		return fmt.Errorf("pod %q on node %q: %w", pod.Name, pod.Spec.NodeName, err)
	}
	if err := callFaultDaemon(ctx, daemonIP, "/revert", containerID, faultType); err != nil {
		return fmt.Errorf("revert fault on pod %q: %w", pod.Name, err)
	}
	return nil
}

// killStressNGScript is the shell one-liner clearCPUStress execs to stop
// cpu-stress: it kills every process in the shared PID namespace except PID
// 1 (the domain-service container's own entrypoint -- addCPUStressContainer
// sets TargetContainerName so the ephemeral container shares that
// container's own PID namespace, so PID 1 there is never stress-ng, the
// spec's Always section) and the exec session's own PID (captured into
// self first, so the script never kills itself mid-loop). This replaces an
// earlier name-matching approach (scanning /proc/*/comm for "stress-ng"
// specifically): stress-ng's own worker/stressor subprocesses can carry
// different /proc/*/comm values, so some load-generating processes could
// survive a name-matched kill while clearCPUStress still reported success
// (Review Triage Log, round 2). Killing everything else in the namespace
// instead doesn't depend on stress-ng's own naming behavior at all. The
// trailing "; true" pins the script's own exit status to 0 regardless of
// how many (if any) other processes existed to kill -- an already-empty
// namespace (besides PID 1 and self) is a silent no-op, not an error.
const killStressNGScript = `self=$$; for p in /proc/[0-9]*; do pid="${p#/proc/}"; [ "$pid" = "1" ] && continue; [ "$pid" = "$self" ] && continue; kill -9 "$pid" 2>/dev/null; done; true`

// clearCPUStress reverses cpu-stress on a single still-existing pod:
// discovers its currently-Running cpu-stress ephemeral container (by the
// cpuStressContainerNamePrefix name prefix -- its full name isn't
// deterministic, newCPUStressContainerName's own doc comment; runningCPUStressContainer
// scans every matching entry, since a pod may carry more than one across
// repeated inject/clear cycles once addCPUStressContainer's own
// no-recollide guard allows re-adding after a Terminated one) and, if
// found, execs killStressNGScript inside it via execCommand. No matching
// container at all, or every matching one already Terminated, is a silent
// no-op -- Kubernetes provides no way to remove or restart an ephemeral
// container once added (this package's own doc comment /
// addCPUStressContainer), so a Terminated one has nothing left to kill. A
// matching Spec entry whose Status the kubelet hasn't reported yet
// (cpuStressContainerPending) is deliberately never folded into that same
// no-op path -- see runningCPUStressContainer's own doc comment.
func clearCPUStress(ctx context.Context, pod corev1.Pod) error {
	containerName, state := runningCPUStressContainer(pod)
	switch state {
	case cpuStressContainerNone:
		return nil
	case cpuStressContainerPending:
		return fmt.Errorf("pod %q has a cpu-stress ephemeral container (%q) the kubelet hasn't reported status for yet -- can't confirm there's nothing to kill, not a safe no-op", pod.Name, containerName)
	}
	if err := execCommand(ctx, k8sclient.Namespace, pod.Name, containerName, []string{"sh", "-c", killStressNGScript}); err != nil {
		return fmt.Errorf("kill cpu-stress process in pod %q container %q: %w", pod.Name, containerName, err)
	}
	return nil
}

// cpuStressContainerState is runningCPUStressContainer's own tristate
// result -- see that function's own doc comment for what each value means
// and why "pending" must never be folded into "none" (spec-6-2's Always
// section, Review Triage Log round 3).
type cpuStressContainerState int

const (
	// cpuStressContainerNone: no cloudbench-fault-cpu-stress-* entry is
	// currently active at all -- nothing to clear.
	cpuStressContainerNone cpuStressContainerState = iota
	// cpuStressContainerRunning: a matching entry is confirmed active (its
	// Status is reported and not Terminated) -- exec-able.
	cpuStressContainerRunning
	// cpuStressContainerPending: a matching Spec entry exists but the
	// kubelet hasn't reported any Status for it yet -- unknown, not safe to
	// treat as "nothing to kill".
	cpuStressContainerPending
)

// runningCPUStressContainer finds pod's own cpu-stress ephemeral container
// state, cross-referencing pod.Spec.EphemeralContainers (populated
// synchronously by addCPUStressContainer's own UpdateEphemeralContainers
// call -- available immediately via the API, no kubelet-propagation delay)
// against pod.Status.EphemeralContainerStatuses (only ever populated once
// the kubelet has actually observed and reported the container, which can
// lag behind a fast inject()-then-clear() by an arbitrary amount).
//
// Deciding "is cpu-stress active" purely from Status (this function's own
// pre-round-3 behavior) silently treated "the kubelet hasn't reported this
// container yet" identically to "nothing was ever added" -- clearCPUStress
// would then no-op and ClearWith would report full success and release
// activeFaults, permanently losing track of a fault that's about to
// actually start running (worse than a retriable failure: silent,
// unretryable data loss). Cross-referencing Spec closes that gap: a
// prefix-matching Spec entry with no corresponding Status entry at all is
// reported as cpuStressContainerPending, which clearCPUStress turns into a
// genuine 502 (activeFaults kept, retryable) rather than a no-op.
//
// Scans every matching Spec entry rather than stopping at the first: once
// addCPUStressContainer's own no-recollide guard began allowing a new
// container to be added after an earlier matching one has Terminated
// (spec-6-2's Always section, Review Triage Log round 2), a pod can carry
// more than one cloudbench-fault-cpu-stress-* entry at once (an old,
// Terminated one from a prior inject/clear cycle alongside a newer,
// Running or still-Pending one), and an old Terminated entry must never
// shadow a newer active/pending one just by appearing first in the list.
func runningCPUStressContainer(pod corev1.Pod) (name string, state cpuStressContainerState) {
	statusByName := make(map[string]corev1.ContainerStatus, len(pod.Status.EphemeralContainerStatuses))
	for _, cs := range pod.Status.EphemeralContainerStatuses {
		statusByName[cs.Name] = cs
	}

	var pendingName string
	for _, ec := range pod.Spec.EphemeralContainers {
		if !strings.HasPrefix(ec.Name, cpuStressContainerNamePrefix) {
			continue
		}
		cs, reported := statusByName[ec.Name]
		if !reported {
			pendingName = ec.Name
			continue
		}
		if cs.State.Terminated == nil {
			return ec.Name, cpuStressContainerRunning
		}
	}
	if pendingName != "" {
		return pendingName, cpuStressContainerPending
	}
	return "", cpuStressContainerNone
}

// execerFunc execs command inside namespace/podName's containerName via the
// pod-exec subresource -- mirrors fault-daemon's own pidResolverFunc/
// faultActionFunc seam convention (cmd/fault-daemon/handlers.go): a function
// type, not a direct call to defaultExecCommand, so clearCPUStress is
// testable via a fake without a real cluster/rest.Config/SPDY upgrade.
type execerFunc func(ctx context.Context, namespace, podName, containerName string, command []string) error

// execCommand is execerFunc's active implementation -- a package-level var
// (not a parameter threaded through Clear/ClearWith, whose signatures are
// pinned to mirror Inject/InjectWith exactly, per the spec's Always
// section), mirroring faultDaemonPort's/faultDaemonToken's own test-only
// override convention: production code never reassigns it, only this
// package's own tests do.
var execCommand execerFunc = defaultExecCommand

// execCommandTimeout bounds defaultExecCommand's own SPDY exec call --
// mirrors faultDaemonHTTPClient's 10s convention for the same reason: an
// unbounded call (unlike this package's other cluster calls, none of which
// previously had a per-call network timeout of their own beyond the
// caller's request context) could otherwise block a clear() request
// indefinitely against a hung/unreachable node.
const execCommandTimeout = 10 * time.Second

// defaultExecCommand is execCommand's real, client-go/remotecommand-backed
// production implementation. Unlike every other client this package builds
// (a plain kubernetes.Interface, built from a *rest.Config purely to
// satisfy that interface), the pod-exec subresource's SPDY upgrade needs
// the real *rest.Config itself (its own TLS/auth transport, not just an
// Interface) -- see spec-6-2's own Code Map for why this seam exists at
// all. It resolves its own
// *rest.Config via k8sclient.LoadConfig(""): every production call site
// reaches Clear with kubeconfigPath="" (cmd/control-plane/main.go's
// runServeWith wires Clear identically to Inject), and LoadConfig is a
// local, non-network read of the pod's own in-cluster service-account
// files, so doing it fresh per call (mirroring Clear's own per-request
// LoadConfig+NewClient) adds no real cost.
func defaultExecCommand(ctx context.Context, namespace, podName, containerName string, command []string) error {
	ctx, cancel := context.WithTimeout(ctx, execCommandTimeout)
	defer cancel()

	cfg, err := k8sclient.LoadConfig("")
	if err != nil {
		return fmt.Errorf("load kubeconfig: %w", err)
	}
	client, err := k8sclient.NewClient(cfg)
	if err != nil {
		return fmt.Errorf("build kubernetes client: %w", err)
	}

	req := client.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(podName).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: containerName,
			Command:   command,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(cfg, http.MethodPost, req.URL())
	if err != nil {
		return fmt.Errorf("build exec executor: %w", err)
	}

	var stderr bytes.Buffer
	if err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: io.Discard, Stderr: &stderr}); err != nil {
		return fmt.Errorf("exec %v: %w (stderr: %s)", command, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// isDomainServiceTarget mirrors api's own isDomainService (internal/
// controlplane/api/metrics.go) -- duplicated here rather than imported
// (api depends on k8sclient and faultinject, and api's own copy is
// unexported), per the spec's Always section: "validated against
// already-loaded Metadata's ServiceEntry.IsDomainService() -- not a new
// hardcoded list." An id that doesn't match any declared entry, or matches
// a kind:datastore entry, is not a domain service target.
func isDomainServiceTarget(metadata k8sclient.Metadata, target string) bool {
	for _, svc := range metadata.Services {
		if svc.Name == target {
			return svc.IsDomainService()
		}
	}
	return false
}

// listTargetPods resolves every pod currently backing target, via the same
// app.kubernetes.io/name=<target> selector every domain-service Deployment's
// pod template carries (resourceusage.go's established convention) -- so
// this covers exactly target's current replica set, regardless of how many
// replicas scale() has set, and touches no other service's pods.
func listTargetPods(ctx context.Context, client kubernetes.Interface, target string) ([]corev1.Pod, error) {
	list, err := client.CoreV1().Pods(k8sclient.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "app.kubernetes.io/name=" + target,
	})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

// -- latency/packet-loss/abort: fault-daemon path (AD-5, AD-1) --

// appliedNetworkFault records enough about one already-applied network
// fault to revert it later: the fault-daemon pod's own IP that accepted
// the /apply call, and the container_id it was applied to -- reusing the
// exact daemon pod already resolved at apply time, rather than re-resolving
// it during revert (which could race a node's fault-daemon pod being
// replaced mid-request).
type appliedNetworkFault struct {
	daemonPodIP string
	containerID string
}

// applyNetworkFault applies faultType to every pod in pods via
// fault-daemon, per pod: resolve its node + container_id from the Pod's
// own already-available status (no new RBAC subresource), find the
// fault-daemon pod on that same node, and POST {container_id, fault_type}
// to it. On the first failure, it reverses every fault already applied to
// an earlier pod in pods (best-effort, logged, never masking the original
// failure) before returning the AD-13 502 envelope -- AD-18's
// never-a-partial-success guarantee.
func applyNetworkFault(ctx context.Context, client kubernetes.Interface, pods []corev1.Pod, faultType string) error {
	var applied []appliedNetworkFault

	for _, pod := range pods {
		containerID, err := podContainerID(pod)
		if err != nil {
			revertNetworkFaults(ctx, applied, faultType)
			return k8sclient.NewFaultApplicationError(fmt.Sprintf("pod %q: %v", pod.Name, err))
		}

		daemonIP, err := findFaultDaemonPodIP(ctx, client, pod.Spec.NodeName)
		if err != nil {
			revertNetworkFaults(ctx, applied, faultType)
			return k8sclient.NewFaultApplicationError(fmt.Sprintf("pod %q on node %q: %v", pod.Name, pod.Spec.NodeName, err))
		}

		if err := callFaultDaemon(ctx, daemonIP, "/apply", containerID, faultType); err != nil {
			revertNetworkFaults(ctx, applied, faultType)
			return k8sclient.NewFaultApplicationError(fmt.Sprintf("apply fault to pod %q: %v", pod.Name, err))
		}

		applied = append(applied, appliedNetworkFault{daemonPodIP: daemonIP, containerID: containerID})
	}

	return nil
}

// revertNetworkFaults calls fault-daemon's /revert for every entry in
// applied, best-effort: a revert failure is logged (it would otherwise
// leave a stray tc/iptables rule on that one pod until a later clear()
// story removes it) but never returned -- the caller is already in the
// middle of reporting the original apply failure, and a revert error must
// never mask or replace it.
func revertNetworkFaults(ctx context.Context, applied []appliedNetworkFault, faultType string) {
	for _, a := range applied {
		if err := callFaultDaemon(ctx, a.daemonPodIP, "/revert", a.containerID, faultType); err != nil {
			log.Printf("faultinject: revert fault_type=%s container=%s via daemon %s: %v", faultType, a.containerID, a.daemonPodIP, err)
		}
	}
}

// podContainerID extracts the pod's single container's runtime container
// ID from its own already-available status (Pod.Status.ContainerStatuses --
// no new RBAC subresource, per the spec's Always section), stripping the
// "<runtime>://" scheme prefix container statuses carry (e.g.
// "containerd://<hash>") -- fault-daemon's own crictl inspect call expects
// the bare id. Every domain-service Deployment in this chart runs exactly
// one container per pod template, so ContainerStatuses[0] is always the
// target container; a pod with no container statuses yet (not yet started)
// is reported as an error rather than silently skipped.
func podContainerID(pod corev1.Pod) (string, error) {
	if len(pod.Status.ContainerStatuses) == 0 {
		return "", fmt.Errorf("pod %q has no container statuses yet (not started)", pod.Name)
	}
	raw := pod.Status.ContainerStatuses[0].ContainerID
	if raw == "" {
		return "", fmt.Errorf("pod %q has an empty container id", pod.Name)
	}
	if idx := strings.Index(raw, "://"); idx >= 0 {
		return raw[idx+len("://"):], nil
	}
	return raw, nil
}

// findFaultDaemonPodIP finds the one fault-daemon pod running on nodeName
// (app.kubernetes.io/name=fault-daemon + a matching pod.Spec.NodeName,
// filtered client-side rather than via a List FieldSelector -- portable
// across both a real cluster and the fake clientset this package's own
// tests use, which doesn't implement arbitrary spec-field selectors) and
// returns its pod IP. A node with no fault-daemon pod (the DaemonSet
// hasn't scheduled there yet, or was never rolled out) is a fault
// application error, not silently skipped. Only a Running pod is matched
// -- during a fault-daemon DaemonSet rollout, an old (Terminating) and new
// (not-yet-Running) pod can transiently coexist on the same node, and
// routing to the terminating one would otherwise apply the fault via a
// daemon process that's about to disappear.
func findFaultDaemonPodIP(ctx context.Context, client kubernetes.Interface, nodeName string) (string, error) {
	list, err := client.CoreV1().Pods(k8sclient.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: faultDaemonLabelSelector,
	})
	if err != nil {
		return "", fmt.Errorf("list fault-daemon pods: %w", err)
	}
	for _, pod := range list.Items {
		if pod.Spec.NodeName == nodeName && pod.Status.Phase == corev1.PodRunning && pod.Status.PodIP != "" {
			return pod.Status.PodIP, nil
		}
	}
	return "", fmt.Errorf("no running fault-daemon pod found on node %q", nodeName)
}

// faultDaemonRequest is the wire body InjectWith POSTs to fault-daemon's
// /apply and /revert -- {"container_id":..., "fault_type":...} exactly, per
// the spec's frozen Always section.
type faultDaemonRequest struct {
	ContainerID string `json:"container_id"`
	FaultType   string `json:"fault_type"`
}

// callFaultDaemon POSTs path ("/apply" or "/revert") to daemonIP on
// faultDaemonPort, with the fixed {container_id, fault_type} body, and
// treats anything other than 200 as a failure -- reading (and including)
// the response body for debuggability.
func callFaultDaemon(ctx context.Context, daemonIP, path, containerID, faultType string) error {
	body, err := json.Marshal(faultDaemonRequest{ContainerID: containerID, FaultType: faultType})
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}

	url := "http://" + daemonIP + ":" + strconv.Itoa(faultDaemonPort) + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+faultDaemonToken)

	resp, err := faultDaemonHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", url, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned %d: %s", url, resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

// -- cpu-stress: native ephemeral-container path (AD-5's own separate
// mechanism, no fault-daemon involvement at all) --

// applyCPUStress adds a stress-ng ephemeral container to every pod in
// pods, targeting each pod's own single domain-service container (so the
// ephemeral container shares its process namespace, per AD-5). On the
// first failure, it does NOT attempt to remove any ephemeral container
// already added to an earlier pod -- Kubernetes' own ephemeral-containers
// subresource provides no mechanism to remove one once added (a
// permanent-for-the-pod's-lifetime API limitation, not a gap in this
// story's own logic); see addCPUStressContainer's own doc comment. The
// reservation is still released (via InjectWith's own deferred
// releaseTarget) so no partial fault is left recorded as *active* even
// though, uniquely for cpu-stress, the physical ephemeral container on an
// already-succeeded pod cannot be un-added -- a documented, unavoidable
// exception to AD-18's revert guarantee for this one fault type.
func applyCPUStress(ctx context.Context, client kubernetes.Interface, pods []corev1.Pod) error {
	for _, pod := range pods {
		if err := addCPUStressContainer(ctx, client, pod); err != nil {
			return k8sclient.NewFaultApplicationError(fmt.Sprintf("add cpu-stress ephemeral container to pod %q: %v", pod.Name, err))
		}
	}
	return nil
}

// addCPUStressContainer adds one stress-ng ephemeral container to pod,
// re-fetching the pod immediately before the update (the ephemeral-
// containers subresource update is itself a full-pod PUT, so it needs the
// pod's current resourceVersion, not the possibly-stale list-time copy
// InjectWith already holds). TargetContainerName is set to the pod's own
// domain-service container name (every Deployment in this chart runs
// exactly one container per pod, per podContainerID's own doc comment), so
// the ephemeral container shares that container's process namespace
// without needing pod-level shareProcessNamespace (AD-5's Design Notes).
//
// If pod already carries a cpu-stress ephemeral container that's still
// Running, or one whose Status the kubelet hasn't reported yet (checked via
// runningCPUStressContainer, not Spec alone -- only the live status reports
// whether an earlier one has since terminated), this is a no-op: a retried
// inject() after a partial cpu-stress failure (applyCPUStress's own doc
// comment -- an earlier pod's ephemeral container can never be removed)
// would otherwise stack a second, third, ... stress-ng process onto the
// same pod on every retry, unbounded -- and skipping on "pending" too
// (rather than only "running") is the conservative choice: without a
// reported Status yet, this function can't tell whether the existing entry
// still needs to run, so it avoids stacking another one on top of an
// unresolved one. If the only matching container(s) are already Terminated
// (e.g. a prior clear() killed it), a new one IS added instead of skipping
// -- otherwise a pod that has ever had cpu-stress injected could never have
// it injected again, contradicting clear()'s own "immediately inject-able
// again" promise (spec-6-2's Always section, Review Triage Log round 2).
// The pod's ephemeral-container list grows by one entry per inject/clear
// cycle as a result -- a permanent, accepted side effect of Kubernetes
// providing no ephemeral-container removal API, not a leak this addresses
// further.
func addCPUStressContainer(ctx context.Context, client kubernetes.Interface, pod corev1.Pod) error {
	if len(pod.Spec.Containers) == 0 {
		return fmt.Errorf("pod has no containers to target")
	}
	targetContainer := pod.Spec.Containers[0].Name

	fresh, err := client.CoreV1().Pods(k8sclient.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get pod: %w", err)
	}

	if name, state := runningCPUStressContainer(*fresh); state != cpuStressContainerNone {
		log.Printf("faultinject: pod %q already has a cpu-stress ephemeral container (%q) that's still active or not yet confirmed by the kubelet, skipping re-add", pod.Name, name)
		return nil
	}

	fresh.Spec.EphemeralContainers = append(fresh.Spec.EphemeralContainers, corev1.EphemeralContainer{
		EphemeralContainerCommon: corev1.EphemeralContainerCommon{
			Name:    newCPUStressContainerName(),
			Image:   cpuStressImage,
			Command: []string{"stress-ng", "--cpu", strconv.Itoa(cpuStressWorkers), "--timeout", "0"},
		},
		TargetContainerName: targetContainer,
	})

	if _, err := client.CoreV1().Pods(k8sclient.Namespace).UpdateEphemeralContainers(ctx, pod.Name, fresh, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update ephemeral containers: %w", err)
	}
	return nil
}

// newCPUStressContainerName builds a unique ephemeral container name --
// see cpuStressContainerNamePrefix's own doc comment for why uniqueness
// matters even within one pod across separate inject() calls.
func newCPUStressContainerName() string {
	return fmt.Sprintf("%s%d", cpuStressContainerNamePrefix, time.Now().UnixNano())
}
