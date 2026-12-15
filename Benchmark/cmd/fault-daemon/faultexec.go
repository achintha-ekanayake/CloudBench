package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// crictlInspectOutput is the minimal shape this daemon needs out of
// `crictl inspect -o json`'s own output: info.pid, the container's host
// PID as seen by the node's own root PID namespace -- exactly what
// nsenter needs to reach into /proc/<pid>/ns/net.
type crictlInspectOutput struct {
	Info struct {
		PID int `json:"pid"`
	} `json:"info"`
}

// resolvePID resolves containerID (already stripped of its
// "<runtime>://" scheme prefix by the control-plane, faultinject.
// podContainerID) to its host PID via crictl inspect against the node's
// own containerd CRI socket (criSocket, this daemon's --cri-socket flag,
// a read-only hostPath mount of /run/containerd/containerd.sock -- see
// the fault-daemon DaemonSet template). No Kubernetes API call is
// involved anywhere in this path (AD-1) -- crictl talks to the local CRI
// socket only.
func resolvePID(ctx context.Context, criSocket, containerID string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "crictl", "-r", criSocket, "inspect", "-o", "json", containerID)
	out, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("crictl inspect %q: %w", containerID, exitErrorWithStderr(err))
	}

	var parsed crictlInspectOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return 0, fmt.Errorf("parse crictl inspect output: %w", err)
	}
	if parsed.Info.PID <= 0 {
		return 0, fmt.Errorf("crictl inspect %q: no usable pid in output", containerID)
	}
	return parsed.Info.PID, nil
}

// newApplyFault returns the production faultActionFunc: it applies
// faultType's magnitude to pid's network namespace via nsenter, dispatching
// to tc/netem (latency, packet-loss) or iptables (abort). faultType is
// guaranteed to be one of supportedFaultTypes by the calling handler.
//
// latencyDelay is the one magnitude that is configured rather than compiled
// in (--latency-delay, AD-14) and is bound in here, at construction, so the
// handler seam faultActionFunc defines stays exactly as it was -- the wire
// (container_id + fault_type) carries no magnitude, and the daemon still
// owns translating a fault_type into a tc/netem argument.
// packetLossPercent remains this package's own constant: packet-loss is out
// of this story's scope.
//
// The caller has already rejected an unusable latencyDelay
// (validateLatencyDelay, main.go), which is why nothing re-checks it per
// request.
func newApplyFault(latencyDelay string) faultActionFunc {
	return func(ctx context.Context, pid int, faultType string) error {
		return applyFault(ctx, pid, faultType, latencyDelay)
	}
}

// applyFault is newApplyFault's body, taking the delay as a parameter so a
// test can drive the dispatch directly without going through the closure.
func applyFault(ctx context.Context, pid int, faultType, latencyDelay string) error {
	switch faultType {
	case faultLatency:
		return runInNetNS(ctx, pid, "tc", "qdisc", "add", "dev", netInterface, "root", "netem", "delay", latencyDelay)
	case faultPacketLoss:
		return runInNetNS(ctx, pid, "tc", "qdisc", "add", "dev", netInterface, "root", "netem", "loss", packetLossPercent)
	case faultAbort:
		if err := runInNetNS(ctx, pid, "iptables", "-A", "INPUT", "-j", "DROP"); err != nil {
			return err
		}
		if err := runInNetNS(ctx, pid, "iptables", "-A", "OUTPUT", "-j", "DROP"); err != nil {
			// Self-cleanup: the INPUT rule just applied above must not
			// leak with nothing on either side ever able to remove it --
			// faultinject's own caller-side revert logic (InjectWith)
			// only reverts pods whose /apply call fully *succeeded*; a
			// pod whose /apply itself failed never reaches that revert
			// list at all.
			if cleanupErr := runInNetNS(ctx, pid, "iptables", "-D", "INPUT", "-j", "DROP"); cleanupErr != nil {
				return fmt.Errorf("%w (additionally failed to clean up the already-applied INPUT rule: %v)", err, cleanupErr)
			}
			return err
		}
		return nil
	default:
		return fmt.Errorf("unsupported fault_type %q", faultType)
	}
}

// revertFault undoes applyFault's own effect on pid's network namespace --
// see this package's main.go doc comment for why this daemon exposes a
// revert path at all (InjectWith's own all-or-nothing partial-failure
// guarantee, AD-18). latency and packet-loss both add a single netem qdisc
// at root, so both revert via the identical `tc qdisc del`; abort reverts
// by deleting the exact two DROP rules applyFault added -- both delete
// attempts always run (even if the first fails), and both failures (if
// any) are reported together via errors.Join rather than the first
// discarding the second.
//
// revertFault treats "already reverted" (nothing left to delete) as
// success, not failure: both `tc qdisc del ... root` and `iptables -D ...`
// return real, non-nil errors when there's nothing left to delete, which
// would otherwise break spec-6-2's own retry-safety guarantee -- a
// clear() retried after a partial failure re-attempts every recorded pod,
// including ones whose revert already genuinely succeeded, and those must
// not fail for real just because there's nothing left to undo (spec-6-2's
// Always section, Review Triage Log round 2). isAlreadyRevertedTCError/
// isAlreadyRevertedIPTablesError recognize each tool's own specific
// not-found/no-such-rule error signature; a failure that doesn't match
// still propagates as a genuine error.
func revertFault(ctx context.Context, pid int, faultType string) error {
	switch faultType {
	case faultLatency, faultPacketLoss:
		if err := runInNetNS(ctx, pid, "tc", "qdisc", "del", "dev", netInterface, "root"); err != nil && !isAlreadyRevertedTCError(err) {
			return err
		}
		return nil
	case faultAbort:
		outErr := runInNetNS(ctx, pid, "iptables", "-D", "OUTPUT", "-j", "DROP")
		if isAlreadyRevertedIPTablesError(outErr) {
			outErr = nil
		}
		inErr := runInNetNS(ctx, pid, "iptables", "-D", "INPUT", "-j", "DROP")
		if isAlreadyRevertedIPTablesError(inErr) {
			inErr = nil
		}
		return errors.Join(outErr, inErr)
	default:
		return fmt.Errorf("unsupported fault_type %q", faultType)
	}
}

// isAlreadyRevertedTCError reports whether err is `tc qdisc del ... root`'s
// own "there's nothing here to delete" signature -- the netlink layer
// reporting no such qdisc exists, rather than a genuine command failure
// (e.g. a permissions error, a bad interface name). Matched by substring
// against the command's own stderr text (runInNetNS's
// exitErrorWithStderr-enriched error), since tc has no structured exit-code
// convention for "not found" specifically.
func isAlreadyRevertedTCError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "No such file or directory") ||
		strings.Contains(msg, "Cannot delete qdisc with handle of zero")
}

// isAlreadyRevertedIPTablesError reports whether err is `iptables -D`'s own
// "no matching rule in that chain" signature -- iptables' own fixed
// message when the exact rule being deleted doesn't exist, rather than a
// genuine command failure.
func isAlreadyRevertedIPTablesError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "Bad rule (does a matching rule exist in that chain?)")
}

// cmdRunnerFunc runs name with args and returns its stdout, wrapping a
// failure via exitErrorWithStderr -- the seam runInNetNS calls through
// instead of shelling out to exec.CommandContext directly, mirroring this
// codebase's own established *Func seam convention (pidResolverFunc/
// faultActionFunc, handlers.go). Lets applyFault's/revertFault's own
// dispatch and error-handling logic (the two fixes above in particular) be
// tested without a real nsenter/tc/iptables or root privileges.
type cmdRunnerFunc func(ctx context.Context, name string, args ...string) ([]byte, error)

// cmdRunner is cmdRunnerFunc's active implementation -- a package-level
// var (not a parameter threaded through applyFault/revertFault, whose own
// signatures are pinned by faultActionFunc, handlers.go), mirroring
// faultinject.faultDaemonPort's own white-box test-only override
// convention: production code never reassigns it, this package's own
// tests do.
var cmdRunner cmdRunnerFunc = defaultCmdRunner

// defaultCmdRunner is cmdRunnerFunc's real, exec.CommandContext-backed
// production implementation.
func defaultCmdRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// runInNetNS runs args[0] with args[1:] inside pid's own network namespace
// via `nsenter --net=/proc/<pid>/ns/net -- <args...>`, per the spec's own
// Always section. It never enters any other namespace (mount, PID, ...) --
// only --net, so the command still sees the node's own root filesystem
// (where tc/iptables/nsenter itself live) while operating on the target
// container's network configuration alone.
func runInNetNS(ctx context.Context, pid int, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	nsenterArgs := append([]string{fmt.Sprintf("--net=/proc/%d/ns/net", pid), "--"}, args...)
	if _, err := cmdRunner(ctx, "nsenter", nsenterArgs...); err != nil {
		return fmt.Errorf("nsenter -- %s: %w", strings.Join(args, " "), exitErrorWithStderr(err))
	}
	return nil
}

// exitErrorWithStderr enriches err with the failed command's own stderr
// output (exec.Cmd.Output only returns *exec.ExitError, whose plain
// Error() text is just an exit-status code -- next to useless for
// debugging a failed tc/iptables/crictl/nsenter invocation without also
// seeing what the tool itself printed).
func exitErrorWithStderr(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
		return fmt.Errorf("%w (stderr: %s)", err, strings.TrimSpace(string(exitErr.Stderr)))
	}
	return err
}
