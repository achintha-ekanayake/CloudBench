package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"

	"cloudbench/internal/controlplane/k8sclient"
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

// workloadRateSetter is the seam NewSetRateHandler drives Workload's
// set_rate() through -- *workloadgen.Generator satisfies it in production
// (cmd/control-plane/main.go). workloadgen.Generator.SetRate itself always
// returns a *k8sclient.LifecycleError directly on every failure path
// (invalid_rate, workload_not_running), but the interface's own type
// (plain error) doesn't enforce that on every implementation/fake -- so
// NewSetRateHandler still applies the same defensive unwrap-or-wrap
// resource_usage.go's resourceUsageQuerier seam needed after Epic 4's
// retro Finding B, rather than trusting the caller.
type workloadRateSetter interface {
	SetRate(ratePerSecond float64) error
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

// setRateRequest is POST /api/workload/rate's request body:
// {"rate": <number>}. Rate is a pointer (not a plain float64) so the
// handler can distinguish "the rate field is missing entirely" (Rate ==
// nil, an AD-13 400 invalid_request_body -- the body never parsed far
// enough to have a rate value at all) from "the rate field is present but
// <= 0" (Rate != nil, forwarded to SetRate, which renders its own
// distinct invalid_rate 400) -- json.Decode alone can't tell those two
// apart against a plain float64 field, since a missing field and an
// explicit 0 would otherwise decode identically.
type setRateRequest struct {
	Rate *float64 `json:"rate"`
}

// setRateResponse is set_rate's success response shape:
// {"state":"running","rate":<number>}. State is always StateRunning on a
// 200 -- SetRate itself rejects the call with workload_not_running before
// ever succeeding while stopped, so there is no other state this response
// could report.
type setRateResponse struct {
	State workloadgen.State `json:"state"`
	Rate  float64           `json:"rate"`
}

// setRateMaxBodyBytes bounds how much of POST /api/workload/rate's request
// body NewSetRateHandler will read before giving up. The decoded shape is
// a single JSON float field ({"rate": <number>}) -- a few dozen bytes at
// most -- so this leaves generous headroom while still rejecting an
// arbitrarily large body before it's fully read into memory (this is the
// first handler in this package that decodes a client-supplied body at
// all; start/stop/status never read r.Body).
const setRateMaxBodyBytes = 1024

// NewSetRateHandler returns an http.Handler serving
// POST /api/workload/rate: Workload's set_rate(rate) (Story 5.2). It caps
// and decodes the JSON request body itself, rendering AD-13's 400
// invalid_request_body envelope on a too-large body, a decode failure, or
// a missing rate field -- before ever calling setter.SetRate -- and
// otherwise forwards the decoded rate to SetRate.
func NewSetRateHandler(setter workloadRateSetter) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, setRateMaxBodyBytes)

		dec := json.NewDecoder(r.Body)
		var body setRateRequest
		decodeErr := dec.Decode(&body)
		// dec.More() closes epic-5-retro-2026-09-18.md Finding I:
		// Decode only reads the first JSON value and, unlike
		// json.Unmarshal, never rejects trailing input on its own --
		// {"rate":50}garbage decodes cleanly otherwise, silently
		// accepting a malformed body as if it were clean.
		if decodeErr == nil && dec.More() {
			decodeErr = errors.New("unexpected trailing data after JSON value")
		}
		if decodeErr != nil || body.Rate == nil {
			detail := "missing \"rate\" field"
			if decodeErr != nil {
				detail = decodeErr.Error()
			}
			writeLifecycleError(w, k8sclient.NewInvalidRequestBodyError(detail))
			return
		}

		if err := setter.SetRate(*body.Rate); err != nil {
			// setter.SetRate is documented to always return a
			// *k8sclient.LifecycleError (workloadRateSetter's own doc
			// comment above), but nothing at this interface's type level
			// enforces that for every implementation/fake -- mirrors
			// resource_usage.go's resourceUsageQuerier seam after Epic 4's
			// retro Finding B. Guarantee a proper AD-13 envelope here
			// instead of trusting the caller, without double-wrapping a
			// *LifecycleError that already arrived correct.
			var lifecycleErr *k8sclient.LifecycleError
			if !errors.As(err, &lifecycleErr) {
				err = &k8sclient.LifecycleError{
					HTTPStatus: http.StatusInternalServerError,
					Code:       "internal_error",
					Message:    fmt.Sprintf("set_rate: %s", err.Error()),
				}
			}
			writeLifecycleError(w, err)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if encErr := json.NewEncoder(w).Encode(setRateResponse{State: workloadgen.StateRunning, Rate: *body.Rate}); encErr != nil {
			log.Printf("api: workload: set_rate: failed to encode response: %v", encErr)
		}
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
