package api

import (
	"encoding/json"
	"log"
	"net/http"

	"cloudbench/internal/controlplane/workloadgen"
)

// workloadStarter is the seam NewStartWorkloadHandler drives Workload's
// start() through -- *workloadgen.Generator satisfies it in production
// (cmd/control-plane/main.go). It's an interface (not the concrete type)
// so the handler is testable against a fake, without a real generator or
// network, mirroring metrics.go's metricsQuerier seam.
type workloadStarter interface {
	Start()
}

// workloadStopper is NewStopWorkloadHandler's analogous seam for
// Workload's stop().
type workloadStopper interface {
	Stop()
}

// workloadStater is NewWorkloadStatusHandler's analogous seam for
// Workload's get_status(). It is a separate, narrower interface from
// workloadStarter/workloadStopper -- rather than one interface bundling
// all three methods -- so each handler is only ever given the one
// capability it actually needs (Start/Stop never need to read State to
// render their own response; see writeWorkloadState below).
type workloadStater interface {
	State() workloadgen.State
}

// workloadStateResponse is start/stop/status's shared response shape:
// {"state":"running"|"stopped"}. Per the spec's Design Notes, this reuses
// Lifecycle's own StatusResult.State field name/value vocabulary
// (k8sclient/status.go) rather than inventing a second one for Workload's
// analogous concept -- it renders a real, factual operational state (the
// generator's own actual running/stopped state), not a derived health
// judgment, so it doesn't conflict with AD-16/Metrics' "no derived health
// label" rule, which governs the Metrics port specifically.
type workloadStateResponse struct {
	State workloadgen.State `json:"state"`
}

// NewStartWorkloadHandler returns an http.Handler serving
// POST /api/workload/start: Workload's start(). Start() on the underlying
// Generator is itself idempotent (workloadgen.Generator's own guarantee:
// calling it while already running spins up no second request loop), so
// this handler always renders the literal post-condition state --
// running -- rather than querying State() separately; it is deliberately
// never given a workloadStater (see workloadStater's own doc comment
// above).
func NewStartWorkloadHandler(gen workloadStarter) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		gen.Start()
		writeWorkloadState(w, workloadgen.StateRunning, "start")
	})
}

// NewStopWorkloadHandler returns an http.Handler serving
// POST /api/workload/stop: Workload's stop(). Mirrors
// NewStartWorkloadHandler exactly, for the opposite transition -- Stop()
// is idempotent the same way Start() is (calling it while already
// stopped is a no-op, never an error).
func NewStopWorkloadHandler(gen workloadStopper) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		gen.Stop()
		writeWorkloadState(w, workloadgen.StateStopped, "stop")
	})
}

// NewWorkloadStatusHandler returns an http.Handler serving
// GET /api/workload/status: Workload's get_status(). Unlike start/stop,
// this renders the generator's real current State() directly -- it has
// no post-condition of its own to assert, so there is nothing to render
// except whatever State() actually reports right now.
func NewWorkloadStatusHandler(gen workloadStater) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		writeWorkloadState(w, gen.State(), "status")
	})
}

// writeWorkloadState renders state as the shared 200 JSON envelope every
// Workload handler above uses. op names the calling handler only for the
// log line on an encode failure (mirrors metrics.go's own per-handler log
// prefixes).
func writeWorkloadState(w http.ResponseWriter, state workloadgen.State, op string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if encErr := json.NewEncoder(w).Encode(workloadStateResponse{State: state}); encErr != nil {
		log.Printf("api: workload: %s: failed to encode response: %v", op, encErr)
	}
}
