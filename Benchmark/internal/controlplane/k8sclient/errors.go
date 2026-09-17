package k8sclient

import (
	"encoding/json"
	"fmt"
)

// LifecycleError is AD-13's error envelope for a lifecycle-mutating
// operation's failure path: an HTTP status code plus a JSON body shaped
// {"error":{"code":"...","message":"..."}}. deploy(), teardown() (Story
// 1.4), and scale() (Story 2.2) all return one of these for a precondition
// failure rather than a bare error, so a future HTTP handler can render the
// envelope directly (via MarshalJSON below) without re-deriving the
// status/code mapping, and the CLI path can print a clear message in the
// meantime.
//
// Message is protocol-neutral: it describes the failure itself, not how
// any particular caller should react to it (e.g. it does not assume a CLI
// is reading it). A caller that wants to add a caller-specific hint --
// such as the CLI suggesting the exact command to run next -- does so
// locally against the returned error, not by baking that hint in here.
type LifecycleError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *LifecycleError) Error() string {
	return e.Message
}

// MarshalJSON renders the AD-13 envelope shape:
// {"error":{"code":"...","message":"..."}}. HTTPStatus is deliberately
// excluded from the body -- it belongs in the HTTP response's own status
// line, not duplicated in the payload.
func (e *LifecycleError) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{
		Error: struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}{Code: e.Code, Message: e.Message},
	})
}

// NewPrerequisitesMissingError builds AD-13's 400 envelope for deploy()
// being called before install()'s prerequisites exist.
func NewPrerequisitesMissingError(detail string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 400,
		Code:       "prerequisites_missing",
		Message:    fmt.Sprintf("deploy: install() prerequisites are missing (%s)", detail),
	}
}

// NewLockHeldError builds AD-13's 409 envelope for a lifecycle-mutating
// operation attempted while another one already holds the lock (lock.go).
func NewLockHeldError(holder string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 409,
		Code:       "lifecycle_operation_in_progress",
		Message:    fmt.Sprintf("a lifecycle-mutating operation is already in progress (holder: %s)", holder),
	}
}

// NewNotDeployedError builds AD-13's 404 envelope for a lifecycle-mutating
// operation being called against something that doesn't exist for it to act
// on: teardown() (Story 1.4) while the Helm release doesn't exist, or
// scale() (Story 2.2) while its target Deployment doesn't exist. operation
// names the caller (e.g. "teardown", "scale") so the message stays specific
// to which operation failed; it was previously hardcoded to "teardown"
// before scale() needed to reuse this same envelope. Per the spec's
// not-deployed-semantics decision (Story 1.4), teardown()'s own check is
// returned regardless of whether install()'s prerequisites still exist --
// teardown() only undoes the deployed workload, not install().
func NewNotDeployedError(operation, detail string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 404,
		Code:       "not_deployed",
		Message:    fmt.Sprintf("%s: nothing is deployed (%s)", operation, detail),
	}
}

// NewUnknownServiceError builds AD-13's 404 envelope for scale() (Story 2.2)
// called with a service_id that isn't one of the four domain services it
// recognizes (frontend, catalog, checkout, orders).
func NewUnknownServiceError(detail string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 404,
		Code:       "unknown_service",
		Message:    fmt.Sprintf("scale: unknown service (%s)", detail),
	}
}

// NewInvalidReplicasError builds AD-13's 400 envelope for scale() (Story
// 2.2) called with a negative replica count. Zero is a valid replica count
// (AD-13) and must never reach this constructor -- only a negative value is
// "unreachable".
func NewInvalidReplicasError(detail string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 400,
		Code:       "invalid_replicas",
		Message:    fmt.Sprintf("scale: invalid replica count (%s)", detail),
	}
}
