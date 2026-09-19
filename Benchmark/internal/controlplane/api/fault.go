package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"cloudbench/internal/controlplane/faultinject"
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

// faultClearer is the seam NewClearFaultHandler drives Fault's
// clear(target) (Story 6.2) through -- mirrors faultInjector's own shape
// exactly: a closure over faultinject.Clear (built once at startup against
// a live cluster + already-loaded Metadata, cmd/control-plane/main.go's
// runServeWith) satisfies it in production, and it's an interface so the
// handler's every I/O Matrix row is testable against a fake.
type faultClearer interface {
	Clear(ctx context.Context, target string) error
}

// clearFaultRequest is POST /api/fault/clear's request body:
// {"target":"..."} only -- clear() never takes a fault_type (the spec's
// Never section: it clears whatever activeFaults[target] currently
// records, not a caller-chosen one).
type clearFaultRequest struct {
	Target string `json:"target"`
}

// clearFaultMaxBodyBytes mirrors injectFaultMaxBodyBytes's own reasoning --
// the decoded shape here is a single short string, smaller still -- but
// derived directly from it, not an independent literal, so the two can
// never silently drift apart if either is retuned.
const clearFaultMaxBodyBytes = injectFaultMaxBodyBytes

// clearFaultResponse is clear()'s success response shape: the request
// field echoed back plus "status":"cleared" -- mirrors
// injectFaultResponse's own shape, including for the "nothing was active"
// no-op case, which clearer.Clear reports as a plain nil (rendered as this
// same 200 response, per the spec's I/O Matrix).
type clearFaultResponse struct {
	Target string `json:"target"`
	Status string `json:"status"`
}

// NewClearFaultHandler returns an http.Handler serving POST
// /api/fault/clear: Fault's clear(target) (Story 6.2) -- mirrors
// NewInjectFaultHandler exactly (request/response shape aside): the same
// MaxBytesReader/trailing-data/metadata-gate/errors.As pattern, and it
// forwards the decoded target unchanged, letting clearer.Clear
// (faultinject.ClearWith) own every other validation the spec's I/O Matrix
// describes (unknown target, no-active-fault no-op, partial failure).
func NewClearFaultHandler(getMetadata func() (k8sclient.Metadata, bool), clearer faultClearer) http.Handler {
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

		r.Body = http.MaxBytesReader(w, r.Body, clearFaultMaxBodyBytes)
		dec := json.NewDecoder(r.Body)
		var body clearFaultRequest
		decodeErr := dec.Decode(&body)
		if decodeErr == nil && dec.More() {
			decodeErr = errors.New("unexpected trailing data after JSON value")
		}
		if decodeErr != nil || body.Target == "" {
			detail := `missing "target" field`
			if decodeErr != nil {
				detail = decodeErr.Error()
			}
			writeLifecycleError(w, k8sclient.NewInvalidRequestBodyError(detail))
			return
		}

		if err := clearer.Clear(r.Context(), body.Target); err != nil {
			// clearer.Clear (faultinject.ClearWith) is documented to always
			// return a *k8sclient.LifecycleError on every failure path, but
			// nothing at this interface's type level enforces that for
			// every implementation/fake -- mirrors NewInjectFaultHandler's
			// own defensive unwrap-or-wrap, per Epic 4 retro Finding B's
			// established pattern.
			var lifecycleErr *k8sclient.LifecycleError
			if !errors.As(err, &lifecycleErr) {
				log.Printf("api: fault: clear: %v", err)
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
		if encErr := json.NewEncoder(w).Encode(clearFaultResponse{Target: body.Target, Status: "cleared"}); encErr != nil {
			log.Printf("api: fault: clear: failed to encode response: %v", encErr)
		}
	})
}

// faultStatuser is the seam NewStatusFaultHandler drives Fault's
// status(target) (Story 6.3) through -- mirrors faultInjector's/
// faultClearer's own shape: a closure over faultinject.Status (built once
// at startup against a live cluster + already-loaded Metadata,
// cmd/control-plane/main.go's runServeWith) satisfies it in production.
// Imports faultinject purely to reuse FaultStatus as this interface's
// return type, mirroring metricsQuerier's own precedent of returning
// metricsquery.Metrics directly rather than duplicating a local shape --
// that precedent covers the type reuse only, the response encoding below
// builds its own local wrapper struct instead.
type faultStatuser interface {
	Status(ctx context.Context, target string) (faultinject.FaultStatus, error)
}

// statusFaultResponse is GET /api/fault/{target}/status's success response
// shape: the request's own target echoed back plus the reported fault_type
// ("" when nothing is active) and pod_names -- mirrors clearFaultResponse's
// shape (an echoed-target field), not NewGetMetricsHandler's direct-encode
// (which has no echoed-target field at all). An empty fault_type alone
// signals "nothing active" (epics.md's own AC wording, the spec's Always
// section) -- no separate boolean.
type statusFaultResponse struct {
	Target    string   `json:"target"`
	FaultType string   `json:"fault_type"`
	PodNames  []string `json:"pod_names"`
}

// NewStatusFaultHandler returns an http.Handler serving
// GET /api/fault/{target}/status: Fault's status(target) (Story 6.3). Its
// GET-only/metadata-ready-gate/path-value preamble mirrors
// resolveDomainService's shape (metrics.go), but is not that shared
// function: it reuses isDomainService (metrics.go's existing helper,
// already generic) for the boolean check and
// k8sclient.NewUnknownFaultTargetError for the 404 -- fault's own error
// family, not resolveDomainService's NewUnknownMetricsTargetError -- so it
// can't share resolveDomainService directly without producing the wrong
// error code for this route.
func NewStatusFaultHandler(getMetadata func() (k8sclient.Metadata, bool), statuser faultStatuser) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		metadata, ready := getMetadata()
		if !ready {
			http.Error(w, "metadata not yet loaded", http.StatusServiceUnavailable)
			return
		}

		target := r.PathValue("target")
		if !isDomainService(metadata, target) {
			writeLifecycleError(w, k8sclient.NewUnknownFaultTargetError(target))
			return
		}

		result, err := statuser.Status(r.Context(), target)
		if err != nil {
			// statuser.Status (faultinject.Status) is documented to always
			// return a *k8sclient.LifecycleError on every failure path, but
			// nothing at this interface's type level enforces that for
			// every implementation/fake -- mirrors NewInjectFaultHandler's/
			// NewClearFaultHandler's own defensive unwrap-or-wrap, per Epic
			// 4 retro Finding B's established pattern.
			var lifecycleErr *k8sclient.LifecycleError
			if !errors.As(err, &lifecycleErr) {
				log.Printf("api: fault: status: %v", err)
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
		if encErr := json.NewEncoder(w).Encode(statusFaultResponse{Target: target, FaultType: result.FaultType, PodNames: result.PodNames}); encErr != nil {
			log.Printf("api: fault: status: failed to encode response: %v", encErr)
		}
	})
}
