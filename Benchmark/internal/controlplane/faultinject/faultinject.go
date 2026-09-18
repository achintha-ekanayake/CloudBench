// Package faultinject implements Fault's inject(target, fault_type) (Story
// 6.1) -- the only Fault operation this story adds; clear()/status() are
// later stories' scope (spec-6-1's Never section). Per AD-5/AD-14/AD-18:
// latency/packet-loss/abort are applied by the fault-daemon DaemonSet (one
// pod per node) via a small HTTP call, reached by the control-plane's own
// Kubernetes API access -- fault-daemon itself never touches the
// Kubernetes API (AD-1). cpu-stress is the deliberate exception AD-5
// describes separately: a native Kubernetes ephemeral container, added
// directly by the control-plane, with no fault-daemon involvement at all.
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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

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

// Fixed magnitudes (spec's Never section: no configurable fault magnitude
// in this story -- easy-to-retune named constants instead, chosen to be
// unambiguously visible in get_metrics's p95/error-rate output, not tuned
// against any specific SLO). latencyDelay/packetLoss are threaded through
// to fault-daemon in the request body's fault_type alone -- fault-daemon
// itself owns translating fault_type into the actual tc/netem magnitude
// (cmd/fault-daemon/main.go); cpuStressWorkers is used directly here, since
// this package builds the ephemeral container's own command line.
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

// releaseTarget drops target's reservation/recording entirely -- used both
// when Inject fails after reserving (the reservation was never a real
// success) and would be reused by a later clear() story.
func releaseTarget(target string) {
	mu.Lock()
	defer mu.Unlock()
	delete(activeFaults, target)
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
// If pod already carries an ephemeral container from an earlier attempt
// (name prefixed with cpuStressContainerNamePrefix), this is a no-op: a
// retried inject() after a partial cpu-stress failure (applyCPUStress's own
// doc comment -- an earlier pod's ephemeral container can never be removed)
// would otherwise stack a second, third, ... stress-ng process onto the
// same pod on every retry, unbounded.
func addCPUStressContainer(ctx context.Context, client kubernetes.Interface, pod corev1.Pod) error {
	if len(pod.Spec.Containers) == 0 {
		return fmt.Errorf("pod has no containers to target")
	}
	targetContainer := pod.Spec.Containers[0].Name

	fresh, err := client.CoreV1().Pods(k8sclient.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get pod: %w", err)
	}

	for _, ec := range fresh.Spec.EphemeralContainers {
		if strings.HasPrefix(ec.Name, cpuStressContainerNamePrefix) {
			log.Printf("faultinject: pod %q already has a cpu-stress ephemeral container (%q) from an earlier attempt, skipping re-add", pod.Name, ec.Name)
			return nil
		}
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
