// Command control-plane is the CloudBench control-plane binary. It is
// dual-mode: a local one-shot CLI (`lifecycle install`) for pre-deploy
// cluster preparation via client-go and the operator's kubeconfig, and
// (from Story 1.2 on) an in-cluster HTTP server (`serve`) exposing the
// Standard's five interfaces.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"k8s.io/client-go/kubernetes"

	"cloudbench/internal/controlplane/k8sclient"
)

// installTimeout bounds how long install() waits on the Kubernetes API
// before giving up. Without it, a cluster that black-holes traffic (rather
// than actively refusing the connection) would hang the CLI forever.
const installTimeout = 30 * time.Second

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "control-plane:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: control-plane <command> ... (commands: %q, %q)", "lifecycle install", "serve")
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
	if len(args) == 0 || args[0] != "install" {
		return errors.New(`usage: control-plane lifecycle install [--kubeconfig path]`)
	}

	fs := flag.NewFlagSet("lifecycle install", flag.ContinueOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to kubeconfig file (overrides KUBECONFIG env and ~/.kube/config)")
	if err := fs.Parse(args[1:]); err != nil {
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

// installWith runs the three Ensure* steps against an already-built client,
// stopping at the first error. Split out from install() as a testable seam:
// it needs no real kubeconfig/cluster, so tests can drive it with a fake or
// deliberately broken kubernetes.Interface.
func installWith(ctx context.Context, client kubernetes.Interface) error {
	if err := k8sclient.EnsureNamespace(ctx, client); err != nil {
		return err
	}
	if err := k8sclient.EnsurePlaceholderSecret(ctx, client); err != nil {
		return err
	}
	if err := k8sclient.EnsurePlaceholderPVC(ctx, client); err != nil {
		return err
	}
	return nil
}

// runServe is a stub. The control-plane's in-cluster HTTP server (exposing
// the Standard's five interfaces per AD-2) is wired up starting Story 1.2.
func runServe(_ []string) error {
	return errors.New("serve: not yet implemented (see Story 1.2+)")
}
