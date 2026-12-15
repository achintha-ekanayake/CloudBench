package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// testLatencyDelay is deliberately neither the flag's default nor the
// chart's value: a test that asserts the configured delay reaches tc's argv
// has to be able to fail when the delay is read from a constant somewhere
// instead of from the parameter, and it cannot do that against a figure that
// also appears as a default.
const testLatencyDelay = "120ms"

// recordedCmd captures one cmdRunner invocation's own name+args, so a test
// can assert exactly which nsenter/tc/iptables command line each fixed
// step actually produced.
type recordedCmd struct {
	name string
	args []string
}

// stubCmdRunner installs a fake cmdRunner for the duration of the calling
// test (restored via t.Cleanup), backed by a caller-supplied per-call
// behavior function -- so applyFault's/revertFault's own dispatch and
// error-handling logic is what's exercised, never a real nsenter/tc/
// iptables or root privileges.
func stubCmdRunner(t *testing.T, behavior func(callIndex int, name string, args []string) ([]byte, error)) *[]recordedCmd {
	t.Helper()
	var calls []recordedCmd
	orig := cmdRunner
	cmdRunner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, recordedCmd{name: name, args: args})
		return behavior(len(calls)-1, name, args)
	}
	t.Cleanup(func() { cmdRunner = orig })
	return &calls
}

// -- applyFault's abort self-cleanup fix --

// TestApplyFault_AbortSelfCleansUpINPUTRuleWhenOUTPUTFails covers the fix:
// if the OUTPUT DROP rule fails to apply after the INPUT DROP rule already
// succeeded, applyFault must remove the INPUT rule before returning --
// otherwise it leaks with nothing on either side (faultinject's own
// caller-side revert logic never reverts a pod whose /apply itself failed)
// ever able to clean it up.
func TestApplyFault_AbortSelfCleansUpINPUTRuleWhenOUTPUTFails(t *testing.T) {
	outputErr := errors.New("iptables: OUTPUT rule failed")
	calls := stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		switch callIndex {
		case 0: // INPUT DROP -- succeeds
			return nil, nil
		case 1: // OUTPUT DROP -- fails
			return nil, outputErr
		case 2: // self-cleanup: DELETE INPUT DROP -- succeeds
			return nil, nil
		default:
			t.Fatalf("unexpected extra cmdRunner call #%d: %+v", callIndex, args)
			return nil, nil
		}
	})

	err := applyFault(context.Background(), 1234, faultAbort, testLatencyDelay)
	if err == nil {
		t.Fatal("applyFault() error = nil, want the OUTPUT failure to propagate")
	}
	if !strings.Contains(err.Error(), "OUTPUT rule failed") {
		t.Fatalf("error = %q, want it to name the underlying OUTPUT failure", err.Error())
	}

	if len(*calls) != 3 {
		t.Fatalf("cmdRunner called %d times, want 3 (INPUT add, OUTPUT add, INPUT cleanup delete): %+v", len(*calls), *calls)
	}
	cleanup := (*calls)[2]
	if cleanup.name != "nsenter" || !containsAll(cleanup.args, "iptables", "-D", "INPUT", "-j", "DROP") {
		t.Fatalf("cleanup call = %+v, want an nsenter -- iptables -D INPUT -j DROP invocation", cleanup)
	}
}

// TestApplyFault_AbortReportsSelfCleanupFailureToo covers the case where
// even the self-cleanup delete fails: both the original OUTPUT failure and
// the cleanup failure must be visible in the returned error, not just one
// silently discarding the other.
func TestApplyFault_AbortReportsSelfCleanupFailureToo(t *testing.T) {
	outputErr := errors.New("iptables: OUTPUT rule failed")
	cleanupErr := errors.New("iptables: cleanup delete failed")
	stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		switch callIndex {
		case 0:
			return nil, nil
		case 1:
			return nil, outputErr
		case 2:
			return nil, cleanupErr
		default:
			return nil, nil
		}
	})

	err := applyFault(context.Background(), 1234, faultAbort, testLatencyDelay)
	if err == nil {
		t.Fatal("applyFault() error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "OUTPUT rule failed") || !strings.Contains(err.Error(), "cleanup delete failed") {
		t.Fatalf("error = %q, want it to mention both the original and the cleanup failure", err.Error())
	}
}

// TestApplyFault_AbortSuccessMakesExactlyTwoCalls is the self-cleanup
// fix's own negative case: no cleanup call happens when both DROP rules
// apply successfully.
func TestApplyFault_AbortSuccessMakesExactlyTwoCalls(t *testing.T) {
	calls := stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		return nil, nil
	})

	if err := applyFault(context.Background(), 1234, faultAbort, testLatencyDelay); err != nil {
		t.Fatalf("applyFault() error = %v, want nil", err)
	}
	if len(*calls) != 2 {
		t.Fatalf("cmdRunner called %d times, want 2 (no cleanup call on success): %+v", len(*calls), *calls)
	}
}

// -- revertFault's abort error-joining fix --

// TestRevertFault_AbortJoinsBothDeleteFailures covers the fix: if both the
// OUTPUT and INPUT delete calls fail, both failures must be visible in the
// returned error (via errors.Join), not just the OUTPUT one silently
// discarding the INPUT one.
func TestRevertFault_AbortJoinsBothDeleteFailures(t *testing.T) {
	outErr := errors.New("iptables: delete OUTPUT rule failed")
	inErr := errors.New("iptables: delete INPUT rule failed")
	calls := stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		switch callIndex {
		case 0:
			return nil, outErr
		case 1:
			return nil, inErr
		default:
			return nil, nil
		}
	})

	err := revertFault(context.Background(), 1234, faultAbort)
	if err == nil {
		t.Fatal("revertFault() error = nil, want both delete failures to propagate")
	}
	if !errors.Is(err, outErr) {
		t.Errorf("error %q does not wrap the OUTPUT delete failure", err.Error())
	}
	if !errors.Is(err, inErr) {
		t.Errorf("error %q does not wrap the INPUT delete failure", err.Error())
	}
	// Both delete attempts must run regardless of the first one's outcome.
	if len(*calls) != 2 {
		t.Fatalf("cmdRunner called %d times, want 2 (both OUTPUT and INPUT delete attempted)", len(*calls))
	}
}

// TestRevertFault_AbortSucceedsWhenBothDeletesSucceed is the error-joining
// fix's own negative case: errors.Join(nil, nil) must still evaluate to a
// nil error, not a non-nil "joined" wrapper around nothing.
func TestRevertFault_AbortSucceedsWhenBothDeletesSucceed(t *testing.T) {
	stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		return nil, nil
	})

	if err := revertFault(context.Background(), 1234, faultAbort); err != nil {
		t.Fatalf("revertFault() error = %v, want nil", err)
	}
}

// -- revertFault's "already reverted" idempotency fix (spec-6-2, round 2) --

// TestRevertFault_TCAlreadyGoneIsTreatedAsSuccess covers the fix: `tc qdisc
// del`'s own "nothing here to delete" error must be swallowed, not
// propagated, for both latency and packet-loss (both revert via the
// identical tc command).
func TestRevertFault_TCAlreadyGoneIsTreatedAsSuccess(t *testing.T) {
	for _, faultType := range []string{faultLatency, faultPacketLoss} {
		stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
			return nil, errors.New("Error: Failed to find qdisc with specified handle.\nRTNETLINK answers: No such file or directory")
		})

		if err := revertFault(context.Background(), 1234, faultType); err != nil {
			t.Fatalf("faultType=%q: revertFault() error = %v, want nil (already-reverted tc qdisc must be treated as success)", faultType, err)
		}
	}
}

// TestRevertFault_TCGenuineFailureStillPropagates is the tc fix's own
// negative case: an error that isn't the specific "already gone" signature
// must still be reported as a real failure.
func TestRevertFault_TCGenuineFailureStillPropagates(t *testing.T) {
	stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		return nil, errors.New("tc: permission denied")
	})

	err := revertFault(context.Background(), 1234, faultLatency)
	if err == nil {
		t.Fatal("revertFault() error = nil, want a genuine tc failure to still propagate")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("error = %q, want it to mention the genuine failure", err.Error())
	}
}

// TestRevertFault_IPTablesAlreadyGoneIsTreatedAsSuccessForBothRules covers
// the fix for abort's own two-rule revert: both OUTPUT and INPUT delete
// calls returning iptables' "no matching rule" signature must be swallowed,
// not propagated (and not errors.Join-ed into a non-nil "joined nothing"
// error either).
func TestRevertFault_IPTablesAlreadyGoneIsTreatedAsSuccessForBothRules(t *testing.T) {
	stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		return nil, errors.New("iptables: Bad rule (does a matching rule exist in that chain?).")
	})

	if err := revertFault(context.Background(), 1234, faultAbort); err != nil {
		t.Fatalf("revertFault() error = %v, want nil (already-reverted iptables rules must be treated as success)", err)
	}
}

// TestRevertFault_IPTablesGenuineFailureStillPropagatesAlongsideAlreadyGone
// covers the mixed case: one rule already gone (suppressed), the other a
// genuine failure (must still propagate, and the suppressed "already gone"
// text must not appear in the reported error).
func TestRevertFault_IPTablesGenuineFailureStillPropagatesAlongsideAlreadyGone(t *testing.T) {
	stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		switch callIndex {
		case 0: // OUTPUT delete -- already gone
			return nil, errors.New("iptables: Bad rule (does a matching rule exist in that chain?).")
		case 1: // INPUT delete -- a genuine failure
			return nil, errors.New("iptables: permission denied")
		default:
			return nil, nil
		}
	})

	err := revertFault(context.Background(), 1234, faultAbort)
	if err == nil {
		t.Fatal("revertFault() error = nil, want the genuine INPUT failure to still propagate")
	}
	if strings.Contains(err.Error(), "Bad rule") {
		t.Errorf("error = %q, want the already-gone OUTPUT failure suppressed, not included", err.Error())
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("error = %q, want it to mention the genuine INPUT failure", err.Error())
	}
}

func containsAll(haystack []string, wants ...string) bool {
	joined := strings.Join(haystack, " ")
	for _, w := range wants {
		if !strings.Contains(joined, w) {
			return false
		}
	}
	return true
}

// -- the configurable latency delay (AD-14) --

// TestApplyFault_LatencyUsesTheConfiguredDelay is the whole point of making
// the magnitude a parameter: the value handed in has to be the value tc
// receives. It asserts the argv position too, since `netem delay` takes its
// magnitude positionally -- a delay that arrived in the wrong slot would be
// a silently different qdisc rather than an error.
func TestApplyFault_LatencyUsesTheConfiguredDelay(t *testing.T) {
	calls := stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		if callIndex > 0 {
			t.Fatalf("unexpected extra cmdRunner call #%d: %+v", callIndex, args)
		}
		return nil, nil
	})

	if err := applyFault(context.Background(), 1234, faultLatency, testLatencyDelay); err != nil {
		t.Fatalf("applyFault() error = %v, want nil", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("cmdRunner called %d times, want 1: %+v", len(*calls), *calls)
	}
	args := (*calls)[0].args
	if !containsAll(args, "tc", "qdisc", "add", "netem", "delay", testLatencyDelay) {
		t.Errorf("argv = %q, want a netem delay of %q", args, testLatencyDelay)
	}
	for i, a := range args {
		if a == "delay" {
			if i+1 >= len(args) || args[i+1] != testLatencyDelay {
				t.Errorf("argv = %q, want %q immediately after `delay`", args, testLatencyDelay)
			}
		}
	}
	if containsAll(args, "250ms") {
		t.Errorf("argv = %q, want no trace of the old compiled-in 250ms magnitude", args)
	}
}

// TestNewApplyFault_BindsTheDelayIntoTheHandlerSeam covers the constructor
// rather than its body: the handler is wired with a faultActionFunc whose
// signature carries no magnitude, so the delay has to survive in the
// closure.
func TestNewApplyFault_BindsTheDelayIntoTheHandlerSeam(t *testing.T) {
	calls := stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		return nil, nil
	})

	var apply faultActionFunc = newApplyFault(testLatencyDelay)
	if err := apply(context.Background(), 1234, faultLatency); err != nil {
		t.Fatalf("newApplyFault(...)(...) error = %v, want nil", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("cmdRunner called %d times, want 1: %+v", len(*calls), *calls)
	}
	if !containsAll((*calls)[0].args, "netem", "delay", testLatencyDelay) {
		t.Errorf("argv = %q, want the constructor's delay %q", (*calls)[0].args, testLatencyDelay)
	}
}

// TestApplyFault_PacketLossIsUnchangedByTheDelay pins this story's own
// boundary: packet-loss keeps its compiled-in magnitude, and a configured
// latency delay must not leak into its qdisc.
func TestApplyFault_PacketLossIsUnchangedByTheDelay(t *testing.T) {
	calls := stubCmdRunner(t, func(callIndex int, name string, args []string) ([]byte, error) {
		return nil, nil
	})

	if err := applyFault(context.Background(), 1234, faultPacketLoss, testLatencyDelay); err != nil {
		t.Fatalf("applyFault() error = %v, want nil", err)
	}
	// Length first, like both siblings above: without it a dispatch
	// regression that makes this case a no-op panics the test binary with
	// an index-out-of-range instead of printing the message below.
	if len(*calls) != 1 {
		t.Fatalf("cmdRunner called %d times, want 1: %+v", len(*calls), *calls)
	}
	args := (*calls)[0].args
	if !containsAll(args, "netem", "loss", packetLossPercent) {
		t.Errorf("argv = %q, want a netem loss of %q", args, packetLossPercent)
	}
	if containsAll(args, testLatencyDelay) || containsAll(args, "delay") {
		t.Errorf("argv = %q, want no delay argument on a packet-loss qdisc", args)
	}
}
