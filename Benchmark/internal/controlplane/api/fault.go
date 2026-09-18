package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"cloudbench/internal/controlplane/k8sclient"
)

// faultInjector is the seam NewInjectFaultHandler drives Fault's
// inject(target, fault_type) through -- a closure over
// faultinject.InjectWith (built once at startup against a live cluster +
// already-loaded Metadata, cmd/control-plane/main.go's runServeWith)
// satisfies it in production. It's an interface (not the concrete
// function) so the handler's every I/O Matrix row is testable against a
// fake, without a live/reachable cluster or fault-daemon, mirroring
// resource_usage.go's resourceUsageQuerier seam.
type faultInjector interface {
	Inject(ctx context.Context, target, faultType string) error
}

// injectFaultRequest is POST /api/fault/inject's request body:
// {"target":"...", "fault_type":"..."} per the spec's I/O Matrix.
type injectFaultRequest struct {
	Target    string `json:"target"`
	FaultType string `json:"fault_type"`
}

// injectFaultMaxBodyBytes bounds how much of the request body this handler
// will read before giving up -- the decoded shape is two short strings, a
// few dozen bytes at most (mirrors workload.go's setRateMaxBodyBytes).
const injectFaultMaxBodyBytes = 1024

// injectFaultResponse is inject()'s success response shape: the two
// request fields echoed back plus "status":"injected", so a caller gets
// unambiguous confirmation of exactly what was applied.
type injectFaultResponse struct {
	Target    string `json:"target"`
	FaultType string `json:"fault_type"`
	Status    string `json:"status"`
}

// NewInjectFaultHandler returns an http.Handler serving
// POST /api/fault/inject: Fault's inject(target, fault_type) (Story 6.1).
// It caps and decodes the JSON request body itself (http.MaxBytesReader,
// dec.More() trailing-data rejection -- mirrors NewSetRateHandler's own
// conventions exactly), rendering AD-13's 400 invalid_request_body
// envelope for a too-large body, a decode failure, or either field being
// empty, before ever calling injector.Inject -- and otherwise forwards the
// decoded target/fault_type unchanged, letting injector.Inject own every
// other validation the spec's I/O Matrix describes (unknown target,
// unsupported fault_type, already-active, partial-failure).
//
// getMetadata is only used for the same "metadata not yet loaded" 503 gate
// every other handler in this package applies (mirrors
// NewGetResourceUsageHandler's resolveDomainService) -- target/fault_type
// validation itself is injector.Inject's own job (faultinject.InjectWith),
// since it needs the already-loaded Metadata for
// ServiceEntry.IsDomainService() regardless of which caller invokes it.
func NewInjectFaultHandler(getMetadata func() (k8sclient.Metadata, bool), injector faultInjector) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if _, ready := getMetadata(); !ready {
			http.Error(w, "metadata not yet loaded", http.StatusServiceUnavailable)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, injectFaultMaxBodyBytes)
		dec := json.NewDecoder(r.Body)
		var body injectFaultRequest
		decodeErr := dec.Decode(&body)
		// dec.More() closes the same gap epic-5-retro-2026-09-18.md
		// Finding I identified for set_rate: Decode alone never rejects
		// trailing input after the first JSON value.
		if decodeErr == nil && dec.More() {
			decodeErr = errors.New("unexpected trailing data after JSON value")
		}
		if decodeErr != nil || body.Target == "" || body.FaultType == "" {
			detail := `missing "target" or "fault_type" field`
			if decodeErr != nil {
				detail = decodeErr.Error()
			}
			writeLifecycleError(w, k8sclient.NewInvalidRequestBodyError(detail))
			return
		}

		if err := injector.Inject(r.Context(), body.Target, body.FaultType); err != nil {
			// injector.Inject (faultinject.InjectWith) is documented to
			// always return a *k8sclient.LifecycleError on every failure
			// path, but nothing at this interface's type level enforces
			// that for every implementation/fake -- mirrors workload.go's/
			// resource_usage.go's own defensive unwrap-or-wrap, per Epic 4
			// retro Finding B's established pattern.
			var lifecycleErr *k8sclient.LifecycleError
			if !errors.As(err, &lifecycleErr) {
				log.Printf("api: fault: inject: %v", err)
				err = &k8sclient.LifecycleError{
					HTTPStatus: http.StatusInternalServerError,
					Code:       "internal_error",
					Message:    err.Error(),
				}
			}
			writeLifecycleError(w, err)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if encErr := json.NewEncoder(w).Encode(injectFaultResponse{Target: body.Target, FaultType: body.FaultType, Status: "injected"}); encErr != nil {
			log.Printf("api: fault: inject: failed to encode response: %v", encErr)
		}
	})
}
