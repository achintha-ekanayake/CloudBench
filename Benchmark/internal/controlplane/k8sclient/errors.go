package k8sclient

import (
	"encoding/json"
	"fmt"
	"time"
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

// NewUnknownMetricsTargetError builds AD-13's 404 envelope for
// get_metrics(service_id) (Story 4.2) called with a service_id that isn't a
// domain service -- unknown entirely, kind:datastore, or the control-plane
// itself (which has no Services[] entry at all). One "not found" check
// covers all three, per the spec's Always section: "one 'not found' check,
// no special-casing" -- unlike NewUnknownServiceError (scale()'s own 404,
// Story 2.2), which this deliberately doesn't reuse: that constructor's
// message text is pinned by Story 2.2's own tests, and Metrics' 404 needs
// its own distinct code ("unknown_metrics_target") anyway.
func NewUnknownMetricsTargetError(serviceID string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 404,
		Code:       "unknown_metrics_target",
		Message:    fmt.Sprintf("get_metrics: %q is not a domain service", serviceID),
	}
}

// NewMetricsQueryError builds AD-13's 502 envelope for get_metrics (Story
// 4.2) failing because Prometheus itself couldn't be queried (unreachable,
// timed out, or returned a query error) -- distinct from
// NewUnknownMetricsTargetError's 404, which never touches Prometheus at
// all: this is a fault in the query path itself, not a statement about
// service_id.
func NewMetricsQueryError(detail string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 502,
		Code:       "metrics_query_failed",
		Message:    fmt.Sprintf("get_metrics: prometheus query failed (%s)", detail),
	}
}

// NewResourceUsageQueryError builds AD-13's 502 envelope for
// get_resource_usage (Story 4.3) failing because the live query path
// itself couldn't complete -- covering two distinct failure modes with one
// constructor: the target's Deployment isn't found even though service_id
// is a recognized domain service (cluster drift -- deploy() never ran, or
// the Deployment was removed out-of-band), and metrics-server itself
// couldn't be queried (unreachable, timed out). Both are "the
// resource-usage query failed," not a statement about service_id, so both
// stay distinct from NewUnknownMetricsTargetError's 404 (which never
// reaches k8sclient.GetResourceUsageWith at all -- that check happens
// entirely in api/resource_usage.go, before this function is ever called).
func NewResourceUsageQueryError(detail string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 502,
		Code:       "resource_usage_query_failed",
		Message:    fmt.Sprintf("get_resource_usage: query failed (%s)", detail),
	}
}

// NewInvalidRateError builds AD-13's 400 envelope for set_rate (Story 5.2,
// workloadgen.Generator.SetRate) called with a rate <= 0. Checked before
// NewWorkloadNotRunningError below: a malformed rate is invalid regardless
// of whether the generator happens to be running right now (this story's
// Design Notes) -- stop() is the correct call for zero, not set_rate(0).
func NewInvalidRateError(rate float64) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 400,
		Code:       "invalid_rate",
		Message:    fmt.Sprintf("set_rate: invalid rate %v (must be > 0)", rate),
	}
}

// NewWorkloadNotRunningError builds AD-13's 400 envelope for set_rate
// (Story 5.2, workloadgen.Generator.SetRate) called while the generator is
// stopped -- rejected outright, never silently queued for the next Start()
// or used to auto-start the generator.
func NewWorkloadNotRunningError() *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 400,
		Code:       "workload_not_running",
		Message:    "set_rate: the workload generator is not running",
	}
}

// NewInvalidRequestBodyError builds AD-13's 400 envelope for a
// lifecycle-mutating HTTP handler's request body failing to decode as the
// JSON shape it expects -- e.g. set_rate's POST /api/workload/rate (Story
// 5.2) given non-JSON or a body missing its required field entirely. detail
// is the underlying decode error, included for debuggability; the body is
// never parsed far enough to have reached any field-level validation (e.g.
// NewInvalidRateError), so this is always a distinct code from those.
func NewInvalidRequestBodyError(detail string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 400,
		Code:       "invalid_request_body",
		Message:    fmt.Sprintf("invalid request body (%s)", detail),
	}
}

// NewUnknownFaultTargetError builds AD-13's 404 envelope for inject(target,
// fault_type) (Story 6.1) called with a target that isn't a declared domain
// service -- unknown entirely, kind:datastore, or the control-plane itself,
// resolved via the same already-loaded Metadata's ServiceEntry.IsDomainService()
// api/metrics.go's isDomainService already uses (Epic 4 retro's established
// mechanism), not a new hardcoded list (the spec's Always section).
func NewUnknownFaultTargetError(target string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 404,
		Code:       "unknown_fault_target",
		Message:    fmt.Sprintf("inject: %q is not a domain service", target),
	}
}

// NewInvalidFaultTypeError builds AD-13's 400 envelope (AD-14) for
// inject(target, fault_type) (Story 6.1) called with a fault_type that
// isn't exactly one of latency/packet-loss/abort/cpu-stress.
func NewInvalidFaultTypeError(faultType string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 400,
		Code:       "invalid_fault_type",
		Message:    fmt.Sprintf("inject: %q is not one of latency, packet-loss, abort, cpu-stress", faultType),
	}
}

// NewFaultAlreadyActiveError builds AD-13's 409 envelope (AD-18) for
// inject(target, fault_type) (Story 6.1) called against a target that
// already has an active fault recorded -- clear() (Story 6.2) must run
// first; the original fault's own recorded state is left untouched by this
// rejection.
func NewFaultAlreadyActiveError(target string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 409,
		Code:       "fault_already_active",
		Message:    fmt.Sprintf("inject: target %q already has an active fault", target),
	}
}

// NewFaultApplicationError builds AD-13's 502 envelope for inject(target,
// fault_type) (Story 6.1) failing partway through applying the fault to its
// recorded pod set -- a fault-daemon HTTP call failing, a fault-daemon pod
// missing on some target pod's node, an ephemeral-container add failing, or
// the underlying pod-list query itself failing. Per the spec's Always
// section, this is always returned only after the control-plane has
// reversed whatever it already applied across the recorded pod set: no
// partial-success state is ever left recorded as active.
func NewFaultApplicationError(detail string) *LifecycleError {
	return &LifecycleError{
		HTTPStatus: 502,
		Code:       "fault_application_failed",
		Message:    fmt.Sprintf("inject: fault application failed (%s)", detail),
	}
}

// NewAutoscalerOwnedError builds AD-13's 409 envelope (CAP-5, Story 8.8)
// for an operation attempted while the autoscaler-owned flag is set: an
// autoscaler under test is the only writer of `replicas` for the duration
// of a run, so a scale that starts after the flag is set is refused rather
// than silently corrupting the run's data.
//
// operation is the refused operation's own name, a parameter rather than
// the hardcoded "scale" it used to be because CAP-4's episode reset
// (Story 8.9) refuses under the same code for the same reason -- the flag
// marks an active run, and a reset during an active run is refused. One
// code with the operation as data beats a second constructor per caller:
// the envelope's shape, status and code are the thing that must not drift.
//
// The message names the marker object and when it was set, so an operator
// reading nothing but this error knows exactly what to clear. It stays
// protocol-neutral per LifecycleError's own contract above -- it names the
// cluster object, not the CLI command that removes it. A marker whose
// setAt did not parse still refuses the operation (presence is the signal)
// and reports its timestamp as unknown.
func NewAutoscalerOwnedError(operation string, ownership AutoscalerOwnership) *LifecycleError {
	when := "an unknown time (the marker carries no parseable setAt)"
	if ownership.SetAtKnown() {
		when = ownership.SetAt.Format(time.RFC3339)
	}
	return &LifecycleError{
		HTTPStatus: 409,
		Code:       "autoscaler_owned",
		Message: fmt.Sprintf(
			"%s: the autoscaler-owned flag is set (configmap %q in namespace %q, set at %s); only the autoscaler under test may change replicas until it is cleared",
			operation, AutoscalerOwnedConfigMapName, Namespace, when,
		),
	}
}
