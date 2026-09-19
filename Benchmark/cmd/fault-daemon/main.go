// Command fault-daemon is the privileged, per-node DaemonSet binary Fault's
// inject() (Story 6.1, AD-5) drives for the three network-namespace-scoped
// fault types (latency, packet-loss, abort). It never talks to the
// Kubernetes API at all (AD-1): its entire job is a small HTTP API --
// POST /apply and POST /revert, both taking {"container_id":...,
// "fault_type":...} -- that resolves a container_id to a host PID via the
// node's containerd CRI socket (crictl inspect, a read-only hostPath-
// mounted /run/containerd/containerd.sock) and shells out to
// nsenter+tc/netem (latency/packet-loss) or nsenter+iptables (abort)
// against that container's own network namespace.
//
// /revert is this daemon's own addition beyond spec-6-1's Code Map, which
// only names /apply -- needed to satisfy the frozen spec's own
// AD-18 "never a partial-success state" requirement (Always section):
// InjectWith (internal/controlplane/faultinject) must be able to reverse a
// fault it already applied to an earlier pod when a later pod in the same
// recorded set fails. It shares /apply's exact wire shape. As of Story 6.2,
// Fault's own clear(target) (faultinject.ClearWith) also calls /revert --
// the same wire contract, unchanged, reused as-is rather than routed
// through a second endpoint (spec-6-2's Design Notes): no per-fault state
// beyond container_id/fault_type was ever needed to reverse a still-running
// container's own network fault.
//
// cpu-stress never reaches this daemon at all (AD-5's own separate
// mechanism: a native Kubernetes ephemeral container, added directly by
// the control-plane -- see faultinject.applyCPUStress).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"cloudbench/internal/httpserver"
)

// The three fault types this daemon ever applies -- cpu-stress is
// deliberately excluded (this file's own doc comment).
const (
	faultLatency    = "latency"
	faultPacketLoss = "packet-loss"
	faultAbort      = "abort"
)

var supportedFaultTypes = map[string]bool{
	faultLatency:    true,
	faultPacketLoss: true,
	faultAbort:      true,
}

// Fixed magnitudes (spec's Never section: no configurable fault magnitude
// in this story) -- chosen to be unambiguously visible in get_metrics's
// p95/error-rate output (spec's Design Notes), not tuned against any
// specific SLO.
const (
	// netInterface assumes the CNI-assigned interface name inside every
	// pod's own network namespace is "eth0" -- an unverified-by-code
	// assumption, scoped explicitly to this project's actual AD-11 target
	// (kind/k3d, whose default CNIs -- kindnet for kind, flannel for k3d --
	// both name a pod's primary interface "eth0"). This is very likely
	// correct for that target specifically, not a general guarantee across
	// every possible CNI (some multi-interface or Multus-based setups name
	// interfaces differently) -- mirrors Story 4.3's own kind/k3d-scoped
	// metrics-server flags (deploy/helm/cloudbench-benchmark/templates/
	// metrics-server-deployment.yaml) in spirit: a named, explicit
	// environment assumption, not a portable default.
	netInterface      = "eth0"
	latencyDelay      = "250ms"
	packetLossPercent = "25%"
)

// commandTimeout bounds each individual crictl/nsenter/tc/iptables
// invocation, so a hung host tool can't stall a request (and the pod's own
// liveness probe) forever.
const commandTimeout = 15 * time.Second

// shutdownTimeout bounds how long fault-daemon waits for in-flight
// requests to finish once asked to shut down (mirrors frontend's/
// control-plane's own serve loop). Set well above commandTimeout, not to
// the same generic 10s every other component uses: a single /apply or
// /revert call can chain up to three sequential commandTimeout-bounded
// host-tool invocations (resolvePID's crictl call, plus applyFault's abort
// case's two iptables calls, plus its own self-cleanup revert on a
// mid-chain failure) -- worst case near 3*commandTimeout. 4*commandTimeout
// keeps a real margin above that worst case, so a SIGTERM arriving
// mid-request doesn't truncate a multi-step host mutation (or its own
// cleanup) partway through.
const shutdownTimeout = 4 * commandTimeout

// requiredHostTools are the external binaries every /apply or /revert call
// ultimately shells out to (cmd/fault-daemon/faultexec.go). Checked once at
// startup, before httpserver.Serve is ever called, rather than per-probe:
// their presence is static per-node configuration (an image/host
// misconfiguration), not a runtime condition that could meaningfully
// change between one /healthz check and the next -- a per-probe check would
// only add flakiness risk for no real benefit. Without this, a node
// missing one of these tools would report /healthz Ready and only fail
// once a real fault is attempted, with no obvious error pointing at the
// cause.
var requiredHostTools = []string{"crictl", "nsenter", "tc", "iptables"}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "fault-daemon:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("fault-daemon", flag.ContinueOnError)
	addr := fs.String("addr", ":8090", "address for fault-daemon's HTTP server to listen on")
	criSocket := fs.String("cri-socket", "unix:///run/containerd/containerd.sock", "containerd CRI socket, passed to crictl's -r flag")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	if err := checkRequiredHostTools(); err != nil {
		return err
	}

	// FAULT_DAEMON_TOKEN authenticates every /apply and /revert caller
	// (control-plane's own faultinject.callFaultDaemon reads the identical
	// env var name) -- sourced from a Kubernetes Secret env value, never a
	// flag/arg, so it never appears in this pod's rendered spec or argv
	// (mirrors cmd/catalog/main.go's own POSTGRES_PASSWORD convention).
	token := os.Getenv("FAULT_DAEMON_TOKEN")

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("fault-daemon: listen on %q: %w", *addr, err)
	}

	log.Printf("fault-daemon: listening on %s", ln.Addr())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mux := http.NewServeMux()
	mux.Handle("/healthz", httpserver.NewHealthHandler())
	mux.HandleFunc("/apply", newApplyHandler(*criSocket, token, resolvePID, applyFault))
	mux.HandleFunc("/revert", newRevertHandler(*criSocket, token, resolvePID, revertFault))

	err = httpserver.Serve(ctx, ln, mux, shutdownTimeout)
	log.Printf("fault-daemon: stopped (err=%v)", err)
	return err
}

// checkRequiredHostTools fails fast, before this process ever starts
// serving, if any of requiredHostTools isn't found on PATH -- see that
// var's own doc comment for why this is a startup check, not a per-probe
// one.
func checkRequiredHostTools() error {
	for _, tool := range requiredHostTools {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("fault-daemon: required host tool %q not found: %w", tool, err)
		}
	}
	return nil
}
