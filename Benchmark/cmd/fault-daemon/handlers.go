package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
)

// maxRequestBodyBytes bounds how much of a POST /apply or /revert request
// body this daemon will read before giving up -- the decoded shape is two
// short strings, a few dozen bytes at most (mirrors api/workload.go's
// setRateMaxBodyBytes).
const maxRequestBodyBytes = 1024

// applyRequest is POST /apply's and POST /revert's shared wire shape --
// {"container_id":..., "fault_type":...} exactly, per the frozen spec's
// Always section (faultinject.faultDaemonRequest is the control-plane's
// own copy of this same shape).
type applyRequest struct {
	ContainerID string `json:"container_id"`
	FaultType   string `json:"fault_type"`
}

// pidResolverFunc resolves a container_id (as carried in a Pod's own
// status.containerStatuses[].containerID, with its "<runtime>://" scheme
// prefix already stripped by the caller) to a host PID via the node's
// containerd CRI socket. It's a function type (not a bare call to
// resolvePID), and newApplyHandler/newRevertHandler take one as a
// parameter, so both handlers are testable against a fake without a real
// containerd socket or root privileges (mirrors the rest of this codebase's
// *Func seam convention, e.g. api/status.go's statusFunc).
type pidResolverFunc func(ctx context.Context, criSocket, containerID string) (int, error)

// faultActionFunc applies or reverts faultType against the process at pid
// -- applyFault/revertFault supply the production implementation; tests
// substitute a fake.
type faultActionFunc func(ctx context.Context, pid int, faultType string) error

// newApplyHandler returns the POST /apply handler: resolve container_id to
// a host PID, then apply faultType's fixed-magnitude effect to that
// process's own network namespace. criSocket is threaded through to
// resolve (fault-daemon's own --cri-socket flag). token is the expected
// bearer token (see authorized's own doc comment) -- fault-daemon's own
// --token-equivalent, sourced from FAULT_DAEMON_TOKEN (main.go).
func newApplyHandler(criSocket, token string, resolve pidResolverFunc, apply faultActionFunc) http.HandlerFunc {
	return newFaultActionHandler(criSocket, token, resolve, apply, "apply", "applied")
}

// newRevertHandler returns the POST /revert handler -- mirrors
// newApplyHandler exactly, just undoing faultType's effect instead of
// applying it. See this package's own doc comment for why this endpoint
// exists at all beyond spec-6-1's literal Code Map.
func newRevertHandler(criSocket, token string, resolve pidResolverFunc, revert faultActionFunc) http.HandlerFunc {
	return newFaultActionHandler(criSocket, token, resolve, revert, "revert", "reverted")
}

// authorized reports whether r carries the exact "Authorization: Bearer
// <token>" header fault-daemon requires (the shared-secret bearer-token
// fix for this daemon's own lack of authentication: it is privileged and
// hostPID, and a NetworkPolicy-only mitigation is unreliable on this
// project's actual kind/k3d target -- kind's default CNI, kindnet, doesn't
// enforce NetworkPolicy at all). An empty expected token (FAULT_DAEMON_TOKEN
// unset/misconfigured) always fails closed -- never treated as "no auth
// required".
func authorized(r *http.Request, token string) bool {
	if token == "" {
		return false
	}
	return r.Header.Get("Authorization") == "Bearer "+token
}

// newFaultActionHandler is /apply's and /revert's shared implementation --
// both endpoints decode the identical request shape, resolve the same PID,
// and differ only in which faultActionFunc they dispatch to and the verb/
// past-tense status word used in their own log/response messages.
func newFaultActionHandler(criSocket, token string, resolve pidResolverFunc, action faultActionFunc, verb, statusWord string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if !authorized(r, token) {
			writeDaemonError(w, http.StatusUnauthorized, "missing or invalid bearer token")
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
		dec := json.NewDecoder(r.Body)
		var req applyRequest
		decodeErr := dec.Decode(&req)
		if decodeErr == nil && dec.More() {
			decodeErr = errors.New("unexpected trailing data after JSON value")
		}
		if decodeErr != nil {
			writeDaemonError(w, http.StatusBadRequest, "invalid request body: "+decodeErr.Error())
			return
		}
		if req.ContainerID == "" {
			writeDaemonError(w, http.StatusBadRequest, "container_id is required")
			return
		}
		if !supportedFaultTypes[req.FaultType] {
			writeDaemonError(w, http.StatusBadRequest, "unsupported fault_type "+req.FaultType)
			return
		}

		pid, err := resolve(r.Context(), criSocket, req.ContainerID)
		if err != nil {
			log.Printf("fault-daemon: %s: resolve container %q: %v", verb, req.ContainerID, err)
			writeDaemonError(w, http.StatusInternalServerError, "resolve container: "+err.Error())
			return
		}

		if err := action(r.Context(), pid, req.FaultType); err != nil {
			log.Printf("fault-daemon: %s: fault_type=%s container=%s pid=%d: %v", verb, req.FaultType, req.ContainerID, pid, err)
			writeDaemonError(w, http.StatusInternalServerError, verb+" fault: "+err.Error())
			return
		}

		writeDaemonOK(w, statusWord)
	}
}

func writeDaemonOK(w http.ResponseWriter, statusWord string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": statusWord})
}

func writeDaemonError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
