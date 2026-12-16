// Command control-plane is the CloudBench control-plane binary. It is
// dual-mode: a local one-shot CLI (`lifecycle install`, `lifecycle deploy`,
// `lifecycle status`, `lifecycle teardown`, `lifecycle scale`,
// `lifecycle autoscaler-owned`, `lifecycle reset`) for pre-deploy cluster
// preparation,
// read-only status queries, teardown, per-service replica scaling via
// client-go/Helm and the operator's kubeconfig, setting/clearing
// CAP-5's autoscaler-owned flag (Story 8.8) that refuses `scale` while an
// autoscaler under test owns replicas, and resetting the application to a
// declared warm baseline between runs (CAP-4, Story 8.9: scale to N, wait
// until every pod is Ready and measured warm through internal/warmjudge,
// purge the message backlog, record a new episode id -- refused while the
// autoscaler-owned flag is set, which is how an active run is detected),
// and an in-cluster HTTP server
// (`serve`) exposing the
// Standard's other interfaces as they're built (a health endpoint plus
// Lifecycle's status() -- GET /api/lifecycle/status, Story 1.3 -- and, as
// of Story 3.2, Metadata's declaration -- GET /api/metadata, gated on a
// startup load that Story 3.3 also fails fast on if the declaration is
// structurally invalid (AD-22) -- see runServeWith's own doc comment for
// how that startup dependency is kept from blocking /healthz itself; and,
// as of Story 4.2, Metrics' list_services()/get_metrics() -- GET
// /api/metrics/services, GET /api/metrics/{service}, backed by a
// Prometheus query adapter (internal/controlplane/metricsquery); and, as
// of Story 4.3, Metrics' get_resource_usage() -- GET
// /api/metrics/{service}/resources, backed directly by client-go and a
// metrics-server clientset (internal/controlplane/k8sclient) rather than
// Prometheus; and, as of Story 5.1, Workload's start()/stop()/
// get_status() -- POST /api/workload/start, POST /api/workload/stop, GET
// /api/workload/status, backed by a rate-limited HTTP load generator
// targeting frontend's POST /orders (internal/controlplane/workloadgen);
// and, as of Story 5.2, Workload's set_rate() -- POST /api/workload/rate,
// re-targeting that same generator's request rate while it runs; and, as
// of Story 6.1, Fault's inject() -- POST /api/fault/inject, backed by
// internal/controlplane/faultinject, which fans a fault out to every pod
// currently backing a domain service via the fault-daemon DaemonSet
// (latency/packet-loss/abort) or a native Kubernetes ephemeral container
// (cpu-stress); and, as of Story 6.2, Fault's clear() -- POST
// /api/fault/clear, reversing whichever fault is currently recorded active
// on a target via the same two mechanisms; and, as of Story 6.3, Fault's
// status() -- GET /api/fault/{target}/status, a read-only report of
// whichever fault_type (if any) is currently recorded active for a target
// -- Story 6.3 was the last of the Standard's five interfaces (Lifecycle,
// Metadata, Metrics, Workload, Fault); `serve` now exposes all of them).
// `install()`/`deploy()`/`teardown()`/`scale()` -- and `autoscaler-owned
// set`/`clear`, which govern `scale()` and inherit its carve-out, and
// `reset`, which composes `scale()` with a warm wait and a NATS purge
// over the operator's own port-forward -- are a
// permanent exception to
// that HTTP exposure, not a later story pending it: each mutates the
// cluster the control-plane's own `serve` Deployment runs in, so they stay
// CLI-only for good -- see spec-1-4's frozen Decision on invocation mode
// for why, specifically for `teardown()`; `scale()` (Story 2.2) is the
// second such carve-out against AD-2's still-unreconciled "no CLI-only
// operations" rule, same pre-existing debt, not new scope creep (see
// spec-2-2's Design Notes).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"k8s.io/client-go/kubernetes"

	"cloudbench/internal/controlplane/api"
	"cloudbench/internal/httpserver"

	"cloudbench/internal/controlplane/faultinject"
	"cloudbench/internal/controlplane/k8sclient"
	"cloudbench/internal/controlplane/metricsquery"
	"cloudbench/internal/controlplane/workloadgen"
	"cloudbench/internal/episode"
	"cloudbench/internal/scaleout"
	"cloudbench/internal/warmjudge"
)

// installTimeout bounds how long install() waits on the Kubernetes API
// before giving up. Without it, a cluster that black-holes traffic (rather
// than actively refusing the connection) would hang the CLI forever.
const installTimeout = 30 * time.Second

// statusTimeout bounds how long status() waits on the Kubernetes API/Helm
// release store before giving up. It is a read-only query (no Helm wait,
// no lock acquisition), so it needs far less budget than installTimeout or
// cliDeployTimeout. It must also stay comfortably below serveShutdownTimeout
// (10s, below): an in-flight status request nearing the full budget just as
// SIGTERM triggers `serve`'s graceful shutdown could otherwise have its
// response cut short by Shutdown's own deadline instead. Keep this in sync
// with the HTTP path's own statusTimeout (internal/controlplane/api/
// status.go) if either changes.
const statusTimeout = 5 * time.Second

// cliDeployTimeout bounds deploy()'s outer context, including Helm's own
// wait for the chart's resources to become ready. As of Story 2.1's full
// four-service topology, retuned from 6m to 12m alongside
// k8sclient.LockLeaseDuration/helmWaitTimeout. It must stay above
// k8sclient.LockLeaseDuration (10m) with margin, so the CLI's own timeout
// never fires first and masks a real Helm timeout/lock-expiry error with a
// generic context-deadline-exceeded; k8sclient's helmWaitTimeout (6m, its
// own inner Helm wait budget) must in turn stay below LockLeaseDuration.
// Keep all three in sync if any one changes.
const cliDeployTimeout = 12 * time.Minute

// cliTeardownTimeout bounds teardown()'s outer context: Helm's own uninstall
// wait plus the (fire-and-forget, non-blocking) namespace delete request.
// It shares cliDeployTimeout's reasoning above -- it must stay above
// k8sclient.LockLeaseDuration (10m) with margin so the CLI's own timeout
// never fires first and masks a real Helm timeout/lock-expiry error, and
// k8sclient's helmWaitTimeout (6m, reused as the Uninstall action's own
// budget) must in turn stay below LockLeaseDuration. Retuned from 6m to
// 12m (matching cliDeployTimeout) alongside LockLeaseDuration/
// helmWaitTimeout so this invariant holds again. Keep all three in sync if
// any one changes.
const cliTeardownTimeout = 12 * time.Minute

// cliScaleTimeout bounds scale()'s outer context. Unlike deploy()/
// teardown(), scale() never waits on Helm or on pod convergence -- it holds
// the lifecycle lock only for a single Deployment patch call (see
// k8sclient.ScaleWith's doc comment) -- so it needs far less budget than
// cliDeployTimeout/cliTeardownTimeout. Matches installTimeout's own budget
// for the same reason (a single quick API call, no wait loop).
// k8sclient.AcquireLock has no internal retry/backoff loop of its own (a
// single Create, and on conflict a single Get+Update) -- its latency is
// ordinary API-server round-trip time, not a wait budget -- so 30s carries
// comfortable margin over LoadConfig+NewClient+AcquireLock+the Patch call.
const cliScaleTimeout = 30 * time.Second

// cliAutoscalerOwnedTimeout bounds `lifecycle autoscaler-owned
// <set|clear|status>`'s own context. Each verb is a single ConfigMap
// Create/Delete/Get against the API server -- no Helm wait, no
// convergence, and (unlike scale()) not even the lifecycle lock -- so it
// shares cliScaleTimeout's/installTimeout's budget for the same reason:
// comfortable margin over LoadConfig+NewClient plus one quick API call.
const cliAutoscalerOwnedTimeout = 30 * time.Second

// cliResetOverheadTimeout is what `lifecycle reset`'s outer context gets
// ON TOP OF the operator's own --timeout, which bounds the warm wait
// alone.
//
// It is additive rather than absolute because the wait's budget is the
// operator's to choose and the reset's own named failure -- "timed out
// waiting for N Ready and warmed replicas, still warming: ..." -- is far
// more useful than a generic context-deadline-exceeded from the CLI. That
// is cliDeployTimeout's reasoning (stay above the inner budget with
// margin so the outer timeout never fires first and masks the real error),
// applied to a budget that is a flag instead of a constant.
//
// The figure is the four steps outside the wait, each at the
// single-quick-API-call budget the constants above already use: the
// autoscaler-owned read, the Deployment read, the episode write, and the
// purge -- which is the one with real hang risk, since it opens a
// port-forward (internal/episode's own forwardReadyTimeout is 30s, with
// natsOpTimeout 10s per JetStream call inside it).
const cliResetOverheadTimeout = 2 * time.Minute

// cliResetDefaultInterval is `lifecycle reset`'s sampling cadence when
// --interval is not given, matching cmd/scaleout-recorder's own default
// for the same reason: CAP-3's per-second rows, reachable because each pod
// is scraped directly rather than read from Prometheus. It is spelled as a
// string because every flag in this file is a string flag.
const cliResetDefaultInterval = "1s"

// serveShutdownTimeout bounds how long `serve` waits for in-flight
// requests to finish once asked to shut down.
const serveShutdownTimeout = 10 * time.Second

// metadataLoadTimeout bounds the k8sclient.LoadMetadata call specifically
// (its ConfigMap Get against the Kubernetes API) -- the only step in
// loadServeMetadata's composition with real network-hang risk; LoadConfig
// and NewClient are local, non-network operations in-cluster and can't
// hang the way a live API call can, so this timeout doesn't (and doesn't
// need to) bound those two. Per AD-12/the spec's Design Notes, this is a
// single Get call with no retry loop and no Helm wait -- matching
// installTimeout's/cliScaleTimeout's own budget for the same reason (a
// single quick API call).
const metadataLoadTimeout = 30 * time.Second

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "control-plane:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: control-plane <command> ... (commands: %q, %q, %q, %q, %q, %q, %q, %q)", "lifecycle install", "lifecycle deploy", "lifecycle status", "lifecycle teardown", "lifecycle scale", "lifecycle autoscaler-owned", "lifecycle reset", "serve")
	}

	switch args[0] {
	case "lifecycle":
		return runLifecycle(args[1:])
	case "serve":
		return runServe(args[1:])
	default:
		return fmt.Errorf("unknown command %q (expected %q or %q)", args[0], "lifecycle", "serve")
	}
}

func runLifecycle(args []string) error {
	if len(args) == 0 {
		return errors.New(`usage: control-plane lifecycle <install|deploy|status|teardown|scale|autoscaler-owned|reset> [--kubeconfig path]`)
	}

	switch args[0] {
	case "install":
		return runLifecycleInstall(args[1:])
	case "deploy":
		return runLifecycleDeploy(args[1:])
	case "status":
		return runLifecycleStatus(args[1:])
	case "teardown":
		return runLifecycleTeardown(args[1:])
	case "scale":
		return runLifecycleScale(args[1:])
	case "autoscaler-owned":
		return runLifecycleAutoscalerOwned(args[1:])
	case "reset":
		return runLifecycleReset(args[1:])
	default:
		return fmt.Errorf(`usage: control-plane lifecycle <install|deploy|status|teardown|scale|autoscaler-owned|reset> [--kubeconfig path] (got %q)`, args[0])
	}
}

func runLifecycleInstall(args []string) error {
	fs := flag.NewFlagSet("lifecycle install", flag.ContinueOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to kubeconfig file (overrides KUBECONFIG env and ~/.kube/config)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	return install(*kubeconfig)
}

// install runs Lifecycle's install() step: idempotently prepares the
// cluster (namespace, placeholder Secret, placeholder PVC) via client-go
// directly, per AD-10. It starts no workload.
func install(kubeconfigPath string) error {
	cfg, err := k8sclient.LoadConfig(kubeconfigPath)
	if err != nil {
		return err
	}

	client, err := k8sclient.NewClient(cfg)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()

	if err := installWith(ctx, client); err != nil {
		return err
	}

	fmt.Printf(
		"install: namespace %q, secret %q, and pvc %q are present\n",
		k8sclient.Namespace, k8sclient.PlaceholderName, k8sclient.PlaceholderName,
	)
	return nil
}

// installWith runs the three Ensure* steps against an already-built
// client, stopping at the first error. The namespace must be created
// before the lifecycle lock is acquired: AcquireLock creates its Lease
// inside the cloudbench namespace (k8sclient.AcquireLock), and on a
// brand-new cluster that namespace doesn't exist yet — install() is the
// one operation responsible for creating it, so it can't take a lock that
// lives inside it first. deploy() doesn't have this problem: it only
// acquires the lock after confirming install()'s prerequisites (including
// the namespace) already exist (k8sclient.DeployWith). Everything after
// the namespace is guarded by the same coordination.k8s.io Lease lock
// deploy() uses (k8sclient.AcquireLock): the frozen spec states the lock
// covers install()/deploy() "now". Split out from install() as a testable
// seam (unchanged from Story 1.1): it needs no real kubeconfig/cluster, so
// tests can drive it with a fake or deliberately broken kubernetes.Interface.
func installWith(ctx context.Context, client kubernetes.Interface) (err error) {
	if err := k8sclient.EnsureNamespace(ctx, client); err != nil {
		return err
	}

	holder := fmt.Sprintf("control-plane-install-%d-%d", os.Getpid(), time.Now().UnixNano())
	releaseLock, lockErr := k8sclient.AcquireLock(ctx, client, holder, k8sclient.OperationInstall)
	if lockErr != nil {
		return lockErr
	}
	defer func() {
		// A fresh, short-timeout context: ctx may already be at or past
		// its own deadline here, and reusing it would make the release
		// call fail immediately in exactly that case (mirrors
		// k8sclient.DeployWith's deferred release).
		releaseCtx, cancel := context.WithTimeout(context.Background(), k8sclient.LockReleaseTimeout)
		defer cancel()
		if relErr := releaseLock(releaseCtx); relErr != nil {
			log.Printf("control-plane: install: failed to release lifecycle lock: %v", relErr)
			if err == nil {
				err = relErr
			}
		}
	}()

	if err := k8sclient.EnsurePlaceholderSecret(ctx, client); err != nil {
		return err
	}
	if err := k8sclient.EnsurePlaceholderPVC(ctx, client); err != nil {
		return err
	}
	return nil
}

func runLifecycleDeploy(args []string) error {
	fs := flag.NewFlagSet("lifecycle deploy", flag.ContinueOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to kubeconfig file (overrides KUBECONFIG env and ~/.kube/config)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	return deploy(*kubeconfig)
}

// deploy runs Lifecycle's deploy() step: verifies install()'s
// prerequisites exist, acquires the lifecycle lock, and runs an idempotent
// Helm install-or-upgrade of the cloudbench-benchmark chart (AD-10). See
// k8sclient.Deploy for the implementation.
func deploy(kubeconfigPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cliDeployTimeout)
	defer cancel()

	installed, err := k8sclient.Deploy(ctx, kubeconfigPath)
	if err != nil {
		var lifecycleErr *k8sclient.LifecycleError
		if errors.As(err, &lifecycleErr) && lifecycleErr.Code == "prerequisites_missing" {
			// The error itself is protocol-neutral; the CLI adds its own
			// caller-specific hint locally rather than that being baked
			// into the error's base message.
			return fmt.Errorf("%w; run `control-plane lifecycle install` first", err)
		}
		return err
	}

	if installed {
		fmt.Printf("deploy: release %q installed in namespace %q\n", k8sclient.ReleaseName, k8sclient.Namespace)
	} else {
		fmt.Printf("deploy: release %q upgraded in namespace %q\n", k8sclient.ReleaseName, k8sclient.Namespace)
	}
	return nil
}

func runLifecycleStatus(args []string) error {
	fs := flag.NewFlagSet("lifecycle status", flag.ContinueOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to kubeconfig file (overrides KUBECONFIG env and ~/.kube/config)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	return status(*kubeconfig)
}

// status runs Lifecycle's status() step: a read-only query over cluster
// state (Helm release existence, lifecycle lock state + held operation, and
// each component's real Kubernetes Deployment readiness), printed as a
// plain-text summary. It works even when nothing has ever been deployed --
// there being no running `serve` to ask in that state is the same
// bootstrapping constraint install() faced (Story 1.1). See
// k8sclient.Status for the implementation, which `serve`'s HTTP handler
// (internal/controlplane/api) also calls.
func status(kubeconfigPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), statusTimeout)
	defer cancel()

	result, err := k8sclient.Status(ctx, kubeconfigPath)
	if err != nil {
		return err
	}

	fmt.Printf("status: %s\n", result.State)
	if result.LockHeld {
		fmt.Printf("  lock: held (operation: %s)\n", result.LockOperation)
	} else {
		fmt.Printf("  lock: free\n")
	}
	fmt.Print(autoscalerOwnedStatusLine(result))
	fmt.Print(episodeStatusLine(result))
	for _, c := range result.Components {
		fmt.Printf("  component %s: ready=%t (%d/%d)\n", c.Name, c.Ready, c.ReadyReplicas, c.DesiredReplicas)
	}
	return nil
}

func runLifecycleTeardown(args []string) error {
	fs := flag.NewFlagSet("lifecycle teardown", flag.ContinueOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to kubeconfig file (overrides KUBECONFIG env and ~/.kube/config)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	return teardown(*kubeconfig)
}

// teardown runs Lifecycle's teardown() step: uninstalls the Helm release
// (control-plane + frontend terminate) and then deletes the cloudbench
// namespace entirely, which cascades to remove install()'s placeholder
// Secret/PVC, Helm's own release-tracking Secrets, and the lifecycle lock
// Lease in one step -- returning the cluster to its exact pre-install()
// state. Deliberately CLI-only, never `serve`-exposed: see spec-1-4's
// frozen Decision on invocation mode. See k8sclient.Teardown for the
// implementation.
func teardown(kubeconfigPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cliTeardownTimeout)
	defer cancel()

	if err := k8sclient.Teardown(ctx, kubeconfigPath); err != nil {
		return err
	}

	fmt.Printf("teardown: release %q uninstalled, deletion of namespace %q requested\n", k8sclient.ReleaseName, k8sclient.Namespace)
	return nil
}

func runLifecycleScale(args []string) error {
	fs := flag.NewFlagSet("lifecycle scale", flag.ContinueOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to kubeconfig file (overrides KUBECONFIG env and ~/.kube/config)")
	service := fs.String("service", "", "domain service to scale (frontend, catalog, checkout, orders)")
	replicas := fs.Int("replicas", 0, "desired replica count (>= 0; required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	if *service == "" {
		return errors.New("--service is required (one of frontend, catalog, checkout, orders)")
	}
	// fs.Visit (rather than checking *replicas against a sentinel) is what
	// distinguishes "--replicas was never passed" from "--replicas -1 was
	// passed" -- the latter must reach scale() itself, since AD-13's 400
	// for a negative replica count is k8sclient.ScaleWith's own validation
	// to report, not something the CLI should shadow with a different
	// error here.
	var replicasSet bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "replicas" {
			replicasSet = true
		}
	})
	if !replicasSet {
		return errors.New("--replicas is required")
	}
	// int32(*replicas) below narrows fs.Int's platform-width int; without
	// this bounds check, a --replicas value outside int32's range would
	// silently wrap (e.g. via overflow) into some other in-range number
	// instead of producing a clear error. This guard is only reachable on
	// platforms where int is wider than int32 (every realistic 64-bit
	// build target); on a 32-bit build int and int32 are the same width,
	// so an out-of-range value fails inside fs.Parse itself instead, with
	// flag's own error text rather than this one.
	if *replicas < math.MinInt32 || *replicas > math.MaxInt32 {
		return fmt.Errorf("--replicas %d is out of range (must fit in a 32-bit signed integer)", *replicas)
	}

	return scale(*kubeconfig, *service, int32(*replicas))
}

// scale runs Lifecycle's scale() step: patches the given domain service's
// Deployment replica count directly via client-go (AD-10), guarded by the
// same cluster-wide lifecycle lock install()/deploy()/teardown() already
// use. Fire-and-forget: it returns once the patch is accepted by the API
// server, without waiting for pods to converge -- convergence is
// observable afterward via `kubectl` (and, for frontend only -- status()'s
// componentDeployments doesn't yet cover catalog/checkout/orders, a
// pre-existing Story 2.1 gap -- via `control-plane lifecycle status` too).
// See k8sclient.ScaleWith for the implementation.
func scale(kubeconfigPath, service string, replicas int32) error {
	ctx, cancel := context.WithTimeout(context.Background(), cliScaleTimeout)
	defer cancel()

	if err := k8sclient.Scale(ctx, kubeconfigPath, service, replicas); err != nil {
		return err
	}

	fmt.Printf(
		"scale: %q patched to %d replicas in namespace %q; convergence not awaited -- check with kubectl (or `control-plane lifecycle status` for frontend)\n",
		service, replicas, k8sclient.Namespace,
	)
	return nil
}

func runLifecycleAutoscalerOwned(args []string) error {
	if len(args) == 0 {
		return errors.New(`usage: control-plane lifecycle autoscaler-owned <set|clear|status> [--kubeconfig path] [--note text]`)
	}
	verb := args[0]
	switch verb {
	case "set", "clear", "status":
	default:
		return fmt.Errorf(`usage: control-plane lifecycle autoscaler-owned <set|clear|status> [--kubeconfig path] [--note text] (got %q)`, verb)
	}

	// A positional verb followed by flags, matching `lifecycle
	// <install|deploy|status|teardown|scale>`'s own shape; --note is a
	// string flag like every other flag in this module (no flag.Bool
	// exists anywhere in it).
	fs := flag.NewFlagSet("lifecycle autoscaler-owned "+verb, flag.ContinueOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to kubeconfig file (overrides KUBECONFIG env and ~/.kube/config)")
	note := fs.String("note", "", "optional free-text note recorded on the marker (set only; ignored by clear/status)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}
	// --note is only meaningful for `set`; silently accepting it on
	// clear/status would let an operator believe a note was recorded when
	// nothing read it.
	if *note != "" && verb != "set" {
		return fmt.Errorf("--note is only valid for `autoscaler-owned set` (got it with %q)", verb)
	}

	return autoscalerOwned(verb, *kubeconfig, *note)
}

// autoscalerOwned runs CAP-5's autoscaler-owned flag commands: set, clear
// or report the cluster-stored marker that makes the autoscaler under test
// the only writer of a domain service's replicas for the duration of a
// run. While it is set, `lifecycle scale` (and cmd/scaleout-recorder's
// --scale-to, which reaches the same k8sclient.ScaleWith) is refused with
// AD-13's 409 `autoscaler_owned`.
//
// Set and clear are CLI-only, like install()/deploy()/teardown()/scale()
// themselves (AD-2's scale() carve-out): a run's ownership is an
// operator's decision made with cluster access, not something the
// in-cluster `serve` surface offers. Reading is not restricted -- the
// flag's state is also on `lifecycle status` and GET
// /api/lifecycle/status. There is deliberately no --force override on
// scale: a guard the same CLI could wave away would protect nothing.
//
// Both mutations are idempotent, so a run script can set at the start and
// clear at the end without ever branching on the current state.
func autoscalerOwned(verb, kubeconfigPath, note string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cliAutoscalerOwnedTimeout)
	defer cancel()

	switch verb {
	case "set":
		ownership, created, err := k8sclient.SetAutoscalerOwned(ctx, kubeconfigPath, note)
		if err != nil {
			return err
		}
		if created {
			fmt.Printf(
				"autoscaler-owned: set at %s -- scale() is now refused in namespace %q until this is cleared\n",
				ownership.SetAt.Format(time.RFC3339), k8sclient.Namespace,
			)
			return nil
		}
		fmt.Printf(
			"autoscaler-owned: already set %s -- left unchanged; scale() remains refused in namespace %q\n",
			sinceText(ownership), k8sclient.Namespace,
		)
		// The existing note, not the one this call passed: --note is
		// recorded only by the call that creates the marker, so showing
		// the stored one is what tells an operator which run owns
		// replicas (and that their own --note went nowhere).
		if ownership.Note != "" {
			fmt.Printf("  note (from the call that set it): %s\n", ownership.Note)
		}
		return nil

	case "clear":
		wasSet, err := k8sclient.ClearAutoscalerOwned(ctx, kubeconfigPath)
		if err != nil {
			return err
		}
		if wasSet {
			fmt.Printf("autoscaler-owned: cleared -- scale() is allowed again in namespace %q\n", k8sclient.Namespace)
			return nil
		}
		fmt.Printf("autoscaler-owned: already clear -- nothing to do; scale() is allowed in namespace %q\n", k8sclient.Namespace)
		return nil

	case "status":
		ownership, err := k8sclient.ReadAutoscalerOwnership(ctx, kubeconfigPath)
		if err != nil {
			return err
		}
		if !ownership.Owned {
			fmt.Printf("autoscaler-owned: clear -- scale() is allowed\n")
			return nil
		}
		fmt.Printf("autoscaler-owned: set %s -- scale() is refused\n", sinceText(ownership))
		if ownership.Note != "" {
			fmt.Printf("  note: %s\n", ownership.Note)
		}
		return nil

	default:
		// Unreachable while runLifecycleAutoscalerOwned validates the
		// verb before calling. Spelled out rather than folded into the
		// status arm so that adding a verb to that allowlist without
		// adding it here fails loudly instead of quietly running status.
		return fmt.Errorf("autoscaler-owned: unsupported verb %q", verb)
	}
}

// autoscalerOwnedStatusLine renders CAP-5's flag for `lifecycle status`'s
// human output. A pure function of the result so every branch is testable
// without a cluster -- including the middle one, which is the only place
// the CLI renders a corrupt marker for an operator.
//
// When the flag is set but its marker carries no parseable setAt,
// StatusResult.AutoscalerOwnedSince is empty while AutoscalerOwned stays
// true: reported as an unknown time rather than quietly as "set", so a
// corrupt marker is visible as one.
func autoscalerOwnedStatusLine(result k8sclient.StatusResult) string {
	switch {
	case result.AutoscalerOwned && result.AutoscalerOwnedSince != "":
		return fmt.Sprintf("  autoscaler-owned: set (since %s) -- scale() is refused\n", result.AutoscalerOwnedSince)
	case result.AutoscalerOwned:
		return "  autoscaler-owned: set (since an unknown time) -- scale() is refused\n"
	default:
		return "  autoscaler-owned: clear\n"
	}
}

// sinceText renders an owned marker's timestamp for an operator, naming
// the unknown-timestamp case rather than printing a zero time: a marker
// whose setAt is missing or unparseable still means owned (presence is the
// signal), and saying so is how that corruption becomes visible.
func sinceText(ownership k8sclient.AutoscalerOwnership) string {
	if !ownership.SetAtKnown() {
		return "(since an unknown time -- the marker carries no parseable setAt)"
	}
	return fmt.Sprintf("(since %s)", ownership.SetAt.Format(time.RFC3339))
}

// episodeStatusLine renders CAP-4's episode id for `lifecycle status`'s
// human output. A pure function of the result so every branch is testable
// without a cluster -- including the middle one, which is a marker whose
// own timestamp did not parse while its id still identifies the episode.
func episodeStatusLine(result k8sclient.StatusResult) string {
	switch {
	case result.EpisodeID != "" && result.EpisodeSince != "":
		return fmt.Sprintf("  episode: %s (since %s)\n", result.EpisodeID, result.EpisodeSince)
	case result.EpisodeID != "":
		return fmt.Sprintf("  episode: %s (since an unknown time)\n", result.EpisodeID)
	default:
		return "  episode: none recorded -- the application has not been reset to a declared baseline\n"
	}
}

func runLifecycleReset(args []string) error {
	// A positional verb with string flags only, matching `lifecycle
	// autoscaler-owned`'s own shape: no flag.Bool, flag.Int, flag.Float64
	// or flag.Duration exists anywhere in this module, so --replicas,
	// --offered-rate, --timeout and --interval are parsed by hand below.
	fs := flag.NewFlagSet("lifecycle reset", flag.ContinueOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to kubeconfig file (overrides KUBECONFIG env and ~/.kube/config)")
	service := fs.String("service", "", "domain service to reset (frontend, catalog, checkout, orders); required")
	replicas := fs.String("replicas", "", "the baseline replica count to reach (>= 1); required")
	thresholds := fs.String("thresholds", "", "path to the YAML threshold artifact the warmed judgement reads (required; the same file cmd/scaleout-recorder takes -- there are no defaults and no preset ships with this tool)")
	offeredRate := fs.String("offered-rate", "", "the whole-service request rate you are offering the application while the reset runs, in req/s (required): the warmed judgement reads served-rate-per-CPU, so a pod receiving no traffic yields no verdict at all. The reset does not drive the load itself")
	timeout := fs.String("timeout", "", "how long to wait for the N replicas to be Ready and measured warm, as a Go duration (required). Values at or below the artifact's window are refused, since the scale is held for one -- but the real minimum for a pod that has to warm is the artifact's window PLUS its warmSustainedFor plus however long the pod takes, so with the shipped thresholds (60s + 30s) budget minutes rather than seconds")
	interval := fs.String("interval", cliResetDefaultInterval, "sampling cadence of the warm wait, as a Go duration; must not exceed the artifact's window")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	// Everything is validated client-side before a single cluster call --
	// the ordering cmd/scaleout-recorder and k8sclient.ScaleWith both
	// follow. A malformed artifact or an unparseable budget must never
	// reach the apiserver, and must certainly never scale anything.
	if *service == "" {
		return errors.New("--service is required (one of frontend, catalog, checkout, orders)")
	}
	if *replicas == "" {
		return errors.New("--replicas is required")
	}
	wanted, err := strconv.ParseInt(*replicas, 10, 32)
	if err != nil {
		return fmt.Errorf("--replicas %q is not an integer: %w", *replicas, err)
	}
	if *thresholds == "" {
		return errors.New("--thresholds is required")
	}
	if *offeredRate == "" {
		return errors.New("--offered-rate is required (the reset cannot judge an application nobody is driving)")
	}
	rate, err := strconv.ParseFloat(*offeredRate, 64)
	if err != nil {
		return fmt.Errorf("--offered-rate %q is not a number: %w", *offeredRate, err)
	}
	waitFor, err := parsePositiveDuration("--timeout", *timeout)
	if err != nil {
		return err
	}
	tick, err := parsePositiveDuration("--interval", *interval)
	if err != nil {
		return err
	}

	th, err := warmjudge.Load(*thresholds)
	if err != nil {
		return err
	}
	if err := th.Validate(); err != nil {
		return fmt.Errorf("thresholds %q: %w", *thresholds, err)
	}

	return reset(*kubeconfig, episode.Options{
		Service:     *service,
		Replicas:    int32(wanted),
		Thresholds:  th,
		OfferedRate: rate,
		Timeout:     waitFor,
		Interval:    tick,
	})
}

// reset runs CAP-4's episode reset: it scales the given domain service to
// the declared replica count, waits until every one of those pods is Ready
// and MEASURED warm (internal/warmjudge's verdict, never the warm-up
// dial's declared marker), purges the checkout -> orders backlog, and
// records a new episode id as cluster state.
//
// Deliberately CLI-only, like install()/deploy()/teardown()/scale() and
// the autoscaler-owned verbs: it mutates the cluster the control-plane's
// own `serve` Deployment runs in, it needs the operator's kubeconfig to
// port-forward NATS, and AD-2 keeps `serve`'s Lifecycle surface
// read-only. Reading the resulting episode id is not restricted -- it is
// on `lifecycle status` and on GET /api/lifecycle/status.
//
// It is refused outright while CAP-5's autoscaler-owned flag is set, which
// is how "a run is active" is detected, so no reset ever scales during a
// run. See internal/episode.Reset for the step order and why it is the
// order it is.
func reset(kubeconfigPath string, opts episode.Options) error {
	// The operator's own --timeout bounds the warm wait; this context has
	// to outlive it so the wait's own named failure is what surfaces. See
	// cliResetOverheadTimeout.
	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout+cliResetOverheadTimeout)
	defer cancel()

	cfg, err := k8sclient.LoadConfig(kubeconfigPath)
	if err != nil {
		return err
	}
	client, err := k8sclient.NewClient(cfg)
	if err != nil {
		return err
	}
	cluster, err := scaleout.NewCluster(kubeconfigPath)
	if err != nil {
		return err
	}
	purger, err := episode.NewNATSPurger(kubeconfigPath)
	if err != nil {
		return err
	}

	result, resetErr := episode.Reset(ctx, episode.Deps{Client: client, Cluster: cluster, Purger: purger}, opts)

	// The per-step report is printed on both paths, and before the error
	// is returned: a refusal's value is in which step refused and what
	// every step before it had already established.
	fmt.Printf("reset: %s -> %d replicas\n", opts.Service, opts.Replicas)
	fmt.Print(result.Report())
	if resetErr != nil {
		return fmt.Errorf("reset refused at step %q: %w", result.FailedStep(), resetErr)
	}
	fmt.Printf("reset: complete -- episode %s is the new baseline\n", result.EpisodeID)
	return nil
}

// parsePositiveDuration mirrors cmd/scaleout-recorder's and
// cmd/profile-runner's helper of the same name, naming the flag being
// checked so one helper serves every duration flag here.
func parsePositiveDuration(field, value string) (time.Duration, error) {
	if value == "" {
		return 0, fmt.Errorf("%s is required", field)
	}
	dur, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s %q is not a valid duration: %w", field, value, err)
	}
	if dur <= 0 {
		return 0, fmt.Errorf("%s %q must be > 0", field, value)
	}
	return dur, nil
}

// runServe starts the control-plane's in-cluster HTTP server (AD-2). It
// exposes a health endpoint, Lifecycle's status()
// (GET /api/lifecycle/status, api.NewLifecycleStatusHandler), Metadata's
// declaration (GET /api/metadata, api.NewMetadataHandler), Metrics'
// list_services()/get_metrics()/get_resource_usage() (GET
// /api/metrics/services, GET /api/metrics/{service}, GET
// /api/metrics/{service}/resources), Workload's start()/stop()/
// get_status()/set_rate() (POST /api/workload/start, POST
// /api/workload/stop, GET /api/workload/status, POST /api/workload/rate,
// api.NewStartWorkloadHandler/NewStopWorkloadHandler/
// NewWorkloadStatusHandler/NewSetRateHandler), and Fault's
// inject()/clear()/status() (POST /api/fault/inject, POST /api/fault/clear,
// GET /api/fault/{target}/status, api.NewInjectFaultHandler/
// NewClearFaultHandler/NewStatusFaultHandler) -- the Standard's fifth and
// last interface, Story 6.1-6.3. All five interfaces are now exposed.
func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "address for the control-plane HTTP server to listen on")
	prometheusAddr := fs.String("prometheus-addr", "http://prometheus:9090", "base URL for the Prometheus HTTP API")
	frontendAddr := fs.String("frontend-addr", "http://frontend:8080", "base URL for the frontend service (Workload's start()/stop() target, AD-2)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("serve: listen on %q: %w", *addr, err)
	}
	return runServeWith(ln, loadServeMetadata, *prometheusAddr, *frontendAddr)
}

// resourceUsageQuerierFunc adapts a plain function to api's
// resourceUsageQuerier interface (unexported in that package, matched
// structurally -- Go interfaces need no shared import to satisfy). It
// mirrors getMetadata's own function-as-seam pattern in runServeWith
// below, so the resource-usage route doesn't need its own named struct
// type just to close over resourceUsageK8sClient/resourceUsageMetricsClient.
type resourceUsageQuerierFunc func(ctx context.Context, service string) (k8sclient.ResourceUsage, error)

// GetResourceUsage satisfies api's resourceUsageQuerier interface.
func (f resourceUsageQuerierFunc) GetResourceUsage(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
	return f(ctx, service)
}

// faultInjectorFunc adapts a plain function to api's faultInjector
// interface (unexported in that package, matched structurally), mirroring
// resourceUsageQuerierFunc immediately above -- so the fault route doesn't
// need its own named struct type just to close over getMetadata.
type faultInjectorFunc func(ctx context.Context, target, faultType string) error

// Inject satisfies api's faultInjector interface.
func (f faultInjectorFunc) Inject(ctx context.Context, target, faultType string) error {
	return f(ctx, target, faultType)
}

// faultClearerFunc adapts a plain function to api's faultClearer interface
// (Story 6.2) -- mirrors faultInjectorFunc immediately above.
type faultClearerFunc func(ctx context.Context, target string) error

// Clear satisfies api's faultClearer interface.
func (f faultClearerFunc) Clear(ctx context.Context, target string) error {
	return f(ctx, target)
}

// faultStatuserFunc adapts a plain function to api's faultStatuser
// interface (Story 6.3) -- mirrors faultClearerFunc immediately above.
type faultStatuserFunc func(ctx context.Context, target string) (faultinject.FaultStatus, error)

// Status satisfies api's faultStatuser interface.
func (f faultStatuserFunc) Status(ctx context.Context, target string) (faultinject.FaultStatus, error) {
	return f(ctx, target)
}

// loadServeMetadata builds a real Kubernetes client and loads Metadata
// exactly once via k8sclient.LoadMetadata (AD-12). kubeconfigPath is empty:
// in-cluster, client-go's own loading rules fall back to the pod's
// in-cluster config/service account instead of a kubeconfig file (mirrors
// api.NewLifecycleStatusHandler("")'s own comment).
//
// This builds its own client once, up front, rather than sharing one with
// NewLifecycleStatusHandler (which builds a fresh client per request): the
// two have different lifecycles by design, not by oversight. Metadata is
// loaded exactly once at startup (AD-12), so a client that only needs to
// live for that one call is the natural fit; status() is a live,
// per-request query by definition, so it needs its own client on each
// call regardless. Sharing one client instance across both wouldn't remove
// either need, just add a second reason to keep it alive.
func loadServeMetadata(ctx context.Context) (k8sclient.Metadata, error) {
	cfg, err := k8sclient.LoadConfig("")
	if err != nil {
		return k8sclient.Metadata{}, err
	}
	client, err := k8sclient.NewClient(cfg)
	if err != nil {
		return k8sclient.Metadata{}, err
	}
	return k8sclient.LoadMetadata(ctx, client, k8sclient.Namespace)
}

// runServeWith implements runServe's real startup sequence against an
// already-bound listener (mirrors httpserver.Serve's own signature: the
// caller binds, this function only uses). Epic 3 retro Finding A:
// `/healthz` (and `/api/lifecycle/status`) start answering as soon as
// Serve's accept loop is running -- never gated behind Metadata -- because
// gating the whole mux behind a startup dependency reproduces Epic 2
// retro Finding A's crash-loop risk (catalog/checkout/orders' liveness
// probe firing before their own startup dependency resolves) in the one
// process every other capability depends on. Metadata is instead loaded
// exactly once via loadMetadata (AD-12) -- never per-request and never on
// a timer/watch -- concurrently with Serve already running, then run
// through Metadata.Validate() (AD-22, Story 3.3); only once both succeed
// does /api/metadata start actually serving it (via the atomic
// metadataHolder api.NewMetadataHandler reads from). Either failure
// triggers the same graceful shutdown a SIGTERM would (stopServe, then
// waiting for Serve to actually finish), so `serve` still exits instead of
// running forever with a permanently-503 /api/metadata. Split out from
// runServe as a testable seam (mirrors status.go's statusFunc pattern):
// loadMetadata is injectable and the listener is caller-supplied (so a
// test can discover its bound address before calling in, the same way
// TestServe_ShutsDownGracefullyOnContextCancel does for httpserver.Serve
// itself), so the fail-fast, success, and not-ready-yet paths can all be
// exercised in tests without a live/configured cluster.
//
// prometheusAddr feeds metricsquery.NewClient (Story 4.2), built up front
// alongside the mux rather than threaded through loadMetadata's own
// async/fail-fast startup gate: unlike LoadMetadata, NewClient makes no
// network call of its own -- it only parses prometheusAddr and configures
// an HTTP round tripper -- so there is no genuine startup race to gate
// /api/metrics/* behind. A malformed prometheusAddr is a startup
// configuration error, reported the same way (closing ln and returning)
// before Serve is ever started.
//
// frontendAddr feeds workloadgen.New (Story 5.1), built up front the same
// way and for the same reason: workloadgen.New makes no network call of
// its own either (it only validates frontendAddr and configures an
// http.Client), so there is no startup race to gate /api/workload/*
// behind. A malformed frontendAddr is a startup configuration error,
// reported the same way as a malformed prometheusAddr above (closing ln
// and returning before Serve is ever started) -- workloadgen.New's own
// validation is what makes this failure surface here instead of silently
// forever at the first tick. Workload's Generator is constructed exactly
// once here and reused across every start()/stop()/get_status()/set_rate()
// request (mirrors metricsClient's own lifetime).
func runServeWith(ln net.Listener, loadMetadata func(ctx context.Context) (k8sclient.Metadata, error), prometheusAddr, frontendAddr string) error {
	log.Printf("control-plane: serve: listening on %s", ln.Addr())

	metricsClient, err := metricsquery.NewClient(prometheusAddr)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("serve: new metrics client: %w", err)
	}

	workloadGen, err := workloadgen.New(frontendAddr)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("serve: new workload generator: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var metadataHolder atomic.Pointer[k8sclient.Metadata]
	getMetadata := func() (k8sclient.Metadata, bool) {
		if m := metadataHolder.Load(); m != nil {
			return *m, true
		}
		return k8sclient.Metadata{}, false
	}

	mux := http.NewServeMux()
	mux.Handle("/healthz", httpserver.NewHealthHandler())
	// kubeconfigPath is empty here: in-cluster, client-go's/Helm's own
	// loading rules fall back to the pod's in-cluster config/service
	// account instead of a kubeconfig file (k8sclient.LoadConfig).
	mux.Handle("/api/lifecycle/status", api.NewLifecycleStatusHandler(""))
	mux.Handle("/api/metadata", api.NewMetadataHandler(getMetadata))
	// "/api/metrics/services" (a literal pattern) takes precedence over
	// "/api/metrics/{service}" (a wildcard pattern) for an exact match on
	// net/http.ServeMux's own precedence rules -- so GET /api/metrics/services
	// always reaches list_services(), never get_metrics("services"). A
	// deliberate, accepted limitation follows from that: if a domain
	// service were ever literally named "services", its metrics would be
	// permanently unreachable through this endpoint (the literal path
	// always wins). Not fixed here -- Metadata's service list is small and
	// human-curated (declared in the chart's own values, not arbitrary
	// external input), not a case worth complicating this routing for.
	mux.Handle("/api/metrics/services", api.NewListServicesHandler(getMetadata))
	mux.Handle("/api/metrics/{service}", api.NewGetMetricsHandler(getMetadata, metricsClient))
	// "/api/metrics/{service}/resources" is a distinct, 3-segment pattern
	// from "/api/metrics/{service}" above (net/http.ServeMux dispatches on
	// segment count/literal-vs-wildcard shape, not just prefix overlap),
	// so this never collides with get_metrics's own route -- GET
	// /api/metrics/catalog/resources always reaches get_resource_usage,
	// never get_metrics("catalog/resources").
	// kubeconfigPath is empty here for the same reason as
	// api.NewLifecycleStatusHandler("") above: in-cluster, client-go's own
	// loading rules fall back to the pod's service account. Unlike
	// metricsClient (Prometheus) above, this deliberately builds a fresh
	// Kubernetes/metrics-server client pair per request (via
	// k8sclient.GetResourceUsage) rather than once here at startup --
	// mirroring NewLifecycleStatusHandler's own per-request client.go
	// LoadConfig/NewClient call. This keeps get_resource_usage from adding
	// a new eager, at-startup kubeconfig dependency that would make
	// `serve` fail to even start answering /healthz in an environment
	// where the kubeconfig/service-account isn't available yet -- a
	// startup-ordering risk none of Story 1.3/4.2's other handlers take on
	// (Metadata's own async load, by contrast, is explicitly designed
	// around exactly this risk -- see this function's own doc comment).
	mux.Handle("/api/metrics/{service}/resources", api.NewGetResourceUsageHandler(getMetadata, resourceUsageQuerierFunc(func(ctx context.Context, service string) (k8sclient.ResourceUsage, error) {
		return k8sclient.GetResourceUsage(ctx, "", service)
	})))
	// Workload's start()/stop()/get_status() (Story 5.1): all three share
	// the one workloadGen built above, never a fresh Generator per
	// request -- start()/stop() must observe/mutate the same running
	// state a concurrent status() (or a later request) reads.
	mux.Handle("/api/workload/start", api.NewStartWorkloadHandler(workloadGen))
	mux.Handle("/api/workload/stop", api.NewStopWorkloadHandler(workloadGen))
	mux.Handle("/api/workload/status", api.NewWorkloadStatusHandler(workloadGen))
	// Workload's set_rate() (Story 5.2): shares the same workloadGen as
	// start/stop/status above -- it mutates the one running generator's
	// request rate in place, never a fresh Generator per request.
	mux.Handle("/api/workload/rate", api.NewSetRateHandler(workloadGen))
	// Fault's inject() (Story 6.1): kubeconfigPath is empty for the same
	// reason as api.NewLifecycleStatusHandler("")/the resource-usage route
	// above -- in-cluster, client-go's own loading rules fall back to the
	// pod's service account. This deliberately builds a fresh Kubernetes
	// client per request via faultinject.Inject (mirroring
	// resourceUsageQuerierFunc's own per-request k8sclient.GetResourceUsage
	// call, for the identical reason: no new eager, at-startup kubeconfig
	// dependency) rather than sharing one client built once here -- the
	// in-memory active-fault map InjectWith itself owns is package-level
	// state, so a fresh client per call still shares that one map.
	mux.Handle("/api/fault/inject", api.NewInjectFaultHandler(getMetadata, faultInjectorFunc(func(ctx context.Context, target, faultType string) error {
		return faultinject.Inject(ctx, "", getMetadata, target, faultType)
	})))
	// Fault's clear() (Story 6.2): wired identically to inject() immediately
	// above -- same empty kubeconfigPath (in-cluster service account), same
	// fresh-client-per-request rationale (faultinject.Clear internally shares
	// the same package-level activeFaults map InjectWith itself owns).
	mux.Handle("/api/fault/clear", api.NewClearFaultHandler(getMetadata, faultClearerFunc(func(ctx context.Context, target string) error {
		return faultinject.Clear(ctx, "", getMetadata, target)
	})))
	// Fault's status() (Story 6.3): "/api/fault/{target}/status" is a
	// distinct, 3-segment path from the "/api/fault/inject"/
	// "/api/fault/clear" 2-segment routes above (net/http.ServeMux
	// dispatches on path/segment shape, so no collision -- method rejection
	// for the wrong verb on any of these three routes is each handler's own
	// job, not the mux's), mirroring "/api/metrics/{service}/resources"'s
	// own nested-under-target pattern.
	// Wired identically to inject()/clear() above -- same empty
	// kubeconfigPath (in-cluster service account), same fresh-client-per-
	// request rationale (faultinject.Status internally reads the same
	// package-level activeFaults map inject()/clear() themselves own, but
	// never mutates it -- status() is read-only end to end).
	mux.Handle("/api/fault/{target}/status", api.NewStatusFaultHandler(getMetadata, faultStatuserFunc(func(ctx context.Context, target string) (faultinject.FaultStatus, error) {
		return faultinject.Status(ctx, "", getMetadata, target)
	})))

	// serveCtx is independently cancelable (via stopServe) so a metadata
	// failure below can trigger Serve's own graceful shutdown without
	// waiting for something else to cancel ctx first; it still inherits
	// ctx's own cancellation (a real SIGTERM) since it's derived from ctx.
	serveCtx, stopServe := context.WithCancel(ctx)
	defer stopServe()
	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- httpserver.Serve(serveCtx, ln, mux, serveShutdownTimeout)
	}()

	metadataCtx, cancel := context.WithTimeout(ctx, metadataLoadTimeout)
	metadata, err := loadMetadata(metadataCtx)
	cancel()
	if err != nil {
		stopServe()
		<-serveErrCh
		if ctx.Err() != nil {
			// ctx (not just metadataCtx's own timeout) is already done: an
			// interrupt/SIGTERM arrived while the metadata load was still in
			// flight. That's a clean shutdown mid-startup, not a metadata
			// failure -- report it the same way a SIGTERM during Serve
			// itself is reported (nil, per httpserver.Serve's own
			// ctx-cancellation contract), not as a startup error.
			log.Printf("control-plane: serve: interrupted during startup")
			return nil
		}
		return fmt.Errorf("serve: load metadata: %w", err)
	}

	// A Validate failure (AD-22: a dangling dependency reference, a domain
	// service missing slo/resources, or a duplicate service name)
	// triggers the same graceful shutdown as
	// above, then fails startup the same way the loadMetadata branch does
	// -- /api/metadata was already serving 503 (never the invalid
	// declaration; Story 3.3) and now stops entirely. Deliberately not
	// symmetric with the loadMetadata branch's ctx.Err() check, though:
	// Validate takes no context and its failure is never caused by an
	// interrupt racing it, only by the content itself being invalid, so
	// treating a coincidental ctx.Err() here as "just a shutdown" would
	// wrongly swallow a genuine validation error instead of reporting it.
	if err := metadata.Validate(); err != nil {
		stopServe()
		<-serveErrCh
		return fmt.Errorf("serve: validate metadata: %w", err)
	}

	// AD-22's rule 4, as of its 2026-12-16 amendment: a declared cycle is an
	// architectural characteristic, not a contract violation, so it is
	// reported here and startup continues. Logged before the declaration is
	// published rather than after, so an operator reading the log top-down
	// sees what /api/metadata is about to start serving. It is the only
	// structural finding that does not stop startup, which is why it says so
	// in as many words -- a line that merely mentioned a cycle would read
	// like the failure it deliberately is not.
	if cycle := metadata.DependencyCycle(); cycle != "" {
		log.Printf("control-plane: serve: the declared dependency topology contains a cycle; this is reported, not rejected, and startup continues:\n%s", cycle)
	}

	metadataHolder.Store(&metadata)

	err = <-serveErrCh
	log.Printf("control-plane: serve: stopped (err=%v)", err)
	return err
}
