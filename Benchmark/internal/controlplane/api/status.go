package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"cloudbench/internal/controlplane/k8sclient"
)

// statusTimeout bounds how long the HTTP status handler waits on the
// Kubernetes API/Helm release store before giving up. It must stay
// comfortably below `serve`'s own serveShutdownTimeout
// (cmd/control-plane/main.go, 10s): otherwise an in-flight status request
// nearing its own deadline just as SIGTERM triggers serve's graceful
// shutdown could have its response cut short by Shutdown's deadline instead
// of returning cleanly on statusTimeout's. Keep the two in sync if either
// changes (mirrors the CLI path's own statusTimeout, cmd/control-plane/
// main.go).
const statusTimeout = 5 * time.Second

// statusFunc matches k8sclient.Status's signature. NewLifecycleStatusHandler
// takes one as a parameter (rather than calling k8sclient.Status directly)
// so its success path -- the 200 JSON response -- can be exercised in tests
// against a fake, without a live/configured cluster, mirroring deploy.go's
// releaser seam.
type statusFunc func(ctx context.Context, kubeconfigPath string) (k8sclient.StatusResult, error)

// NewLifecycleStatusHandler returns an http.Handler serving
// GET /api/lifecycle/status: Lifecycle's status() query, rendered as JSON.
// It shares k8sclient.Status's/StatusWith's read-only status logic with the
// CLI's `lifecycle status` subcommand (cmd/control-plane/main.go) -- both
// paths call the same underlying function, per the spec's dual-mode
// invocation decision.
//
// kubeconfigPath is normally empty when called from `serve`: in-cluster,
// client-go's/Helm's own loading rules fall back to the pod's in-cluster
// config/service account instead of a kubeconfig file. It is threaded
// through (rather than hard-coded) for parity with the CLI path.
//
// The returned handler is a plain http.HandlerFunc, not its own
// http.ServeMux: it only checks the GET method itself. Routing on the
// /api/lifecycle/status path is the caller's job -- cmd/control-plane/
// main.go's own top-level mux (its mux.Handle("/api/lifecycle/status", ...)
// call) is the only place that path string needs to appear.
func NewLifecycleStatusHandler(kubeconfigPath string) http.Handler {
	return newLifecycleStatusHandler(kubeconfigPath, k8sclient.Status)
}

func newLifecycleStatusHandler(kubeconfigPath string, statusFn statusFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), statusTimeout)
		defer cancel()

		result, err := statusFn(ctx, kubeconfigPath)
		if err != nil {
			writeLifecycleError(w, err)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if encErr := json.NewEncoder(w).Encode(result); encErr != nil {
			log.Printf("api: lifecycle status: failed to encode response: %v", encErr)
		}
	}
}

// writeLifecycleError renders err using AD-13's error envelope
// ({"error":{"code":"...","message":"..."}}) with the matching HTTP status
// code. status() itself never returns a *k8sclient.LifecycleError today (it
// has no 400/409-style precondition to fail on -- it's purely
// observational), but this keeps the response shape consistent with the
// rest of the API and future-proofs the handler for a status()-level
// failure mode that does warrant one.
func writeLifecycleError(w http.ResponseWriter, err error) {
	var lifecycleErr *k8sclient.LifecycleError
	if !errors.As(err, &lifecycleErr) {
		log.Printf("api: lifecycle status: %v", err)
		lifecycleErr = &k8sclient.LifecycleError{
			HTTPStatus: http.StatusInternalServerError,
			Code:       "internal_error",
			Message:    err.Error(),
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(lifecycleErr.HTTPStatus)
	_ = json.NewEncoder(w).Encode(lifecycleErr)
}
