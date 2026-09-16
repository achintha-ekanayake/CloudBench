// Command frontend is the `frontend` domain service. As of Story 1.2 it is
// a minimal net/http service with a health endpoint only -- it carries no
// calls to `catalog`/`checkout` (they don't exist until Epic 2) and no
// metricsmw instrumentation (Epic 4's job). Its only job here is to prove
// its pod runs and its Service resolves.
//
// It is deliberately self-contained rather than importing anything from
// cloudbench/internal/controlplane/*: the control-plane / data-plane split
// (control-plane owns all Kubernetes/Helm access; domain services carry no
// control logic) means frontend should not depend on control-plane
// internals even where a handler happens to look similar. The generic
// health handler and serve loop it does use, internal/httpserver, is a
// neutral package outside internal/controlplane for exactly this reason.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"cloudbench/internal/httpserver"
)

// shutdownTimeout bounds how long frontend waits for in-flight requests to
// finish once asked to shut down.
const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "frontend:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("frontend", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "address for the frontend HTTP server to listen on")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("frontend: listen on %q: %w", *addr, err)
	}

	log.Printf("frontend: listening on %s", ln.Addr())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err = httpserver.Serve(ctx, ln, httpserver.NewHealthHandler(), shutdownTimeout)
	log.Printf("frontend: stopped (err=%v)", err)
	return err
}
