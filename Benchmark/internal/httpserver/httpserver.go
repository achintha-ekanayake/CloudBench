// Package httpserver holds small HTTP server building blocks shared by
// every binary in this repo: a generic health handler and a graceful-
// shutdown serve loop. It is deliberately its own package, outside
// internal/controlplane, so that data-plane binaries (frontend, and future
// catalog/checkout/orders) can depend on it without pulling in any
// control-plane-specific code -- keeping the control-plane / data-plane
// split real in the import graph, not just in prose.
package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// NewHealthHandler returns an http.Handler serving a single /healthz
// endpoint, used as a service's own liveness/readiness probe target (via
// the Helm chart's Deployment templates). It reports only that the process
// is up and can serve HTTP -- no dependency checks, and no derived health
// judgment (HEALTHY/DEGRADED/FAILED); that stays out of the benchmark
// entirely per AD-16.
func NewHealthHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", handleHealthz)
	return mux
}

func handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// Serve runs an HTTP server on ln with handler until either ctx is
// cancelled (graceful shutdown, bounded by shutdownTimeout) or the server
// itself fails first (returned immediately, without waiting on ctx at
// all). That second case matters concretely: without it, a server that
// fails to Serve (e.g. its listener breaks) before ctx is ever cancelled
// would hang the process forever waiting on <-ctx.Done() instead of
// exiting -- in Kubernetes that reads as "Running", not
// "CrashLoopBackOff", silently defeating the restart policy that would
// otherwise recover it.
func Serve(ctx context.Context, ln net.Listener, handler http.Handler, shutdownTimeout time.Duration) error {
	srv := &http.Server{Handler: handler}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		// The server exited on its own before ctx was ever cancelled.
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return <-errCh
}
