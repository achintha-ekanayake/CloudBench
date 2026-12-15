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
	"regexp"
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

// packetLossPercent is still a fixed magnitude (spec-observable-latency-fault's
// own Never section keeps packet-loss and abort out of scope) -- chosen to be
// unambiguously visible in get_metrics's p95/error-rate output, not tuned
// against any specific SLO. The latency delay used to sit here beside it and
// no longer does: AD-14 specifies `latency` as a CONFIGURABLE delay, and the
// one magnitude compiled in here (250ms) was never held against the readiness
// probe it has to survive -- E1 run 20261214T154235Z-e1 recorded
// replicas_ready falling to 0 of 3 under it, which silenced the very RED
// channel the fault exists to be visible in. It is now --latency-delay, fed
// from the chart and bounded at render time (templates/_fault.tpl).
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
	packetLossPercent = "25%"
)

// defaultLatencyDelay is the --latency-delay flag's default, and it is
// MEASURED: fault-magnitude/runs/ holds a ladder of eight recorded runs
// against catalog at 50 req/s (2026-12-15), with 100ms confirmed twice --
// replicas_ready held at replicas_desired by the Metrics port and the API
// server across every sample of both fault windows, nothing restarted, and
// reported p95 rose from 4.75ms to 242.5ms. fault-magnitude/README.md
// states what that figure is worth: the histogram's default buckets put
// every request in the (100, 250] bucket, so the reported p95 overstates
// the latency, and no candidate up to the chart's 166ms ceiling failed at
// all. It stays comfortably inside the render bound either way (6 x 100ms =
// 600ms of modelled per-probe cost against a 1s probe timeout). The chart
// always passes the flag explicitly, so this default only governs a daemon
// run by hand -- and it has to equal the chart's value, which
// TestDefaultLatencyDelay_MatchesTheChart enforces.
const defaultLatencyDelay = "100ms"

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
	latencyDelay := fs.String("latency-delay", defaultLatencyDelay, "delay tc/netem applies to a `latency` fault's target, as a Go duration (AD-14); bounded against each faultable service's probe timeout at render time by the chart")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	// Parsed and rejected here, before anything serves, rather than handed
	// to tc on the first /apply: `tc qdisc add ... netem delay <garbage>`
	// fails per-request, inside a fault injection the operator is already
	// measuring, and reports itself as a 500 from one pod rather than as a
	// misconfigured daemon. Same reasoning as checkRequiredHostTools --
	// static per-node configuration is checked once at startup.
	if err := validateLatencyDelay(*latencyDelay); err != nil {
		return err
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

	// The magnitude is logged because nothing else records it: /apply's wire
	// and get_fault_status both carry fault_type alone, so without this line
	// a recorded run could not state which delay produced it except by
	// inferring it from values.yaml as of that date.
	log.Printf("fault-daemon: listening on %s (latency fault delay %s)", ln.Addr(), *latencyDelay)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mux := http.NewServeMux()
	mux.Handle("/healthz", httpserver.NewHealthHandler())
	// The delay is bound into the apply function here rather than added to
	// faultActionFunc's signature: AD-13's inject request schema and this
	// daemon's own applyRequest wire (container_id + fault_type) are
	// unchanged by a configurable magnitude -- the daemon still owns
	// translating a fault_type into a tc/netem magnitude, it just no longer
	// compiles the magnitude in. /revert needs no delay: `tc qdisc del dev
	// eth0 root` removes whatever qdisc is there.
	mux.HandleFunc("/apply", newApplyHandler(*criSocket, token, resolvePID, newApplyFault(*latencyDelay)))
	mux.HandleFunc("/revert", newRevertHandler(*criSocket, token, resolvePID, revertFault))

	err = httpserver.Serve(ctx, ln, mux, shutdownTimeout)
	log.Printf("fault-daemon: stopped (err=%v)", err)
	return err
}

// validateLatencyDelay rejects a --latency-delay this daemon would hand to
// tc unparsed. It accepts exactly what time.ParseDuration does and nothing
// negative or zero: netem's own `delay 0ms` is a legal no-op qdisc, which
// would report a fault applied while changing nothing at all -- the single
// worst outcome available here, since the control-plane, get_fault_status
// and an E1 run would all agree a fault was active while the request path
// was untouched.
//
// It is deliberately NOT the only check on this value. The chart bounds it
// against each faultable service's probe timeout at render time
// (templates/_fault.tpl); this one only ensures a syntactically usable
// duration reaches tc, because a daemon run by hand never passes through
// Helm at all.
func validateLatencyDelay(raw string) error {
	d, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("fault-daemon: --latency-delay %q is not a duration: %w", raw, err)
	}
	if d <= 0 {
		return fmt.Errorf("fault-daemon: --latency-delay %q is not positive; netem accepts `delay 0ms` as a no-op qdisc, so a zero or negative delay would report a fault applied while leaving the request path untouched", raw)
	}
	// time.ParseDuration is wider than tc. iproute2's own get_time accepts
	// s/sec/secs, ms/msec/msecs and us/usec/usecs and nothing else, so a
	// perfectly valid Go duration like "1000ns" or "500µs" parses here and
	// is then rejected by the tool it is an argument to -- per request, as a
	// 500 from one pod, inside a fault window somebody is already measuring.
	// Narrowed to ms or s. It does NOT floor the value -- "0.5ms" is a legal
	// ms spelling -- which is why the magnitude floor is its own check
	// above. The chart enforces both rules identically at render time
	// (templates/_fault.tpl); this is the half that covers a daemon run by
	// hand.
	if !latencyDelaySpelling.MatchString(raw) {
		return fmt.Errorf("fault-daemon: --latency-delay %q is not a spelling tc can read; write it in milliseconds or seconds (100ms, 0.5s, 1s). iproute2's get_time accepts s/ms/us spellings only, so ns and \u00b5s reach `netem delay` and fail there, and anything below 1ms is undetectable against a 4.75ms healthy p95", raw)
	}
	// The floor, checked after the spelling rule and separately from it: a
	// fractional ms ("0.5ms") is a legal ms spelling, so the spelling rule
	// floors nothing. Same reason as the zero check one step weaker -- the
	// measured healthy p95 on the request path is 4.75ms, so a
	// sub-millisecond delay perturbs nothing a measurement can see while
	// every component still reports a fault active. Order matters: a value
	// tc cannot read at all is reported as that rather than as a magnitude
	// problem, which is also the order templates/_fault.tpl checks in.
	if d < time.Millisecond {
		return fmt.Errorf("fault-daemon: --latency-delay %q is below the 1ms floor; the measured healthy p95 on the request path is 4.75ms, so a sub-millisecond delay perturbs nothing a measurement can see while every component still reports a fault active", raw)
	}
	return nil
}

// latencyDelaySpelling is the subset of Go duration SPELLINGS `tc` can
// parse -- see validateLatencyDelay. It says nothing about magnitude; the
// floor and the zero check are separate. It
// mirrors templates/_fault.tpl's own regex deliberately; the two halves
// refusing different values is worse than the duplication.
var latencyDelaySpelling = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?(ms|s)$`)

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
