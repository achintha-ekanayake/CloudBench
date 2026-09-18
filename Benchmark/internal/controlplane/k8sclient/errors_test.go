package k8sclient

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLifecycleError_MarshalJSON(t *testing.T) {
	err := &LifecycleError{HTTPStatus: 400, Code: "prerequisites_missing", Message: "something is missing"}

	body, marshalErr := json.Marshal(err)
	if marshalErr != nil {
		t.Fatalf("json.Marshal() error = %v, want nil", marshalErr)
	}

	var decoded struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}

	if decoded.Error.Code != "prerequisites_missing" {
		t.Errorf("error.code = %q, want %q", decoded.Error.Code, "prerequisites_missing")
	}
	if decoded.Error.Message != "something is missing" {
		t.Errorf("error.message = %q, want %q", decoded.Error.Message, "something is missing")
	}

	// HTTPStatus must not leak into the body -- it belongs in the HTTP
	// response's own status line.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("json.Unmarshal() into raw map error = %v, want nil", err)
	}
	if _, ok := raw["HTTPStatus"]; ok {
		t.Errorf("marshaled body unexpectedly contains HTTPStatus: %s", body)
	}
}

func TestNewPrerequisitesMissingError_MessageIsProtocolNeutral(t *testing.T) {
	err := NewPrerequisitesMissingError(`namespace "cloudbench" not found`)

	if err.HTTPStatus != 400 {
		t.Errorf("HTTPStatus = %d, want 400", err.HTTPStatus)
	}
	// The base message must not assume a CLI reader -- no baked-in
	// "run `control-plane lifecycle install`" hint. Callers add their own
	// caller-specific hint locally if they want one.
	if got := err.Error(); strings.Contains(got, "run `control-plane") {
		t.Errorf("Error() = %q, want no CLI-specific hint baked in", got)
	}
}

func TestNewNotDeployedError_Is404(t *testing.T) {
	err := NewNotDeployedError("teardown", `release "cloudbench-benchmark" not found`)

	if err.HTTPStatus != 404 {
		t.Errorf("HTTPStatus = %d, want 404", err.HTTPStatus)
	}
	if err.Code != "not_deployed" {
		t.Errorf("Code = %q, want %q", err.Code, "not_deployed")
	}
	if !strings.Contains(err.Error(), "teardown") {
		t.Errorf("Error() = %q, want it to name the operation %q", err.Error(), "teardown")
	}
}

// TestNewNotDeployedError_OperationIsGeneralized covers the generalization
// this story (2.2) made to what was previously a hardcoded "teardown:"
// prefix: scale() reuses the same 404 envelope for its own not-yet-deployed
// case, with its own operation name in the message instead of teardown()'s.
func TestNewNotDeployedError_OperationIsGeneralized(t *testing.T) {
	err := NewNotDeployedError("scale", `deployment "catalog" not found`)

	if err.HTTPStatus != 404 {
		t.Errorf("HTTPStatus = %d, want 404", err.HTTPStatus)
	}
	if err.Code != "not_deployed" {
		t.Errorf("Code = %q, want %q", err.Code, "not_deployed")
	}
	if strings.Contains(err.Error(), "teardown") {
		t.Errorf("Error() = %q, want no hardcoded teardown-specific text", err.Error())
	}
	if !strings.Contains(err.Error(), "scale") {
		t.Errorf("Error() = %q, want it to name the operation %q", err.Error(), "scale")
	}
}

func TestNewUnknownServiceError_Is404(t *testing.T) {
	err := NewUnknownServiceError(`service "bogus" is not a domain service`)

	if err.HTTPStatus != 404 {
		t.Errorf("HTTPStatus = %d, want 404", err.HTTPStatus)
	}
	if err.Code != "unknown_service" {
		t.Errorf("Code = %q, want %q", err.Code, "unknown_service")
	}
}

func TestNewInvalidReplicasError_Is400(t *testing.T) {
	err := NewInvalidReplicasError("replicas -1 is negative")

	if err.HTTPStatus != 400 {
		t.Errorf("HTTPStatus = %d, want 400", err.HTTPStatus)
	}
	if err.Code != "invalid_replicas" {
		t.Errorf("Code = %q, want %q", err.Code, "invalid_replicas")
	}
}

func TestNewUnknownMetricsTargetError_Is404(t *testing.T) {
	err := NewUnknownMetricsTargetError("bogus")

	if err.HTTPStatus != 404 {
		t.Errorf("HTTPStatus = %d, want 404", err.HTTPStatus)
	}
	if err.Code != "unknown_metrics_target" {
		t.Errorf("Code = %q, want %q", err.Code, "unknown_metrics_target")
	}
	if !strings.Contains(err.Error(), "bogus") {
		t.Errorf("Error() = %q, want it to name the offending service_id %q", err.Error(), "bogus")
	}
}

func TestNewMetricsQueryError_Is502(t *testing.T) {
	err := NewMetricsQueryError("dial tcp: connection refused")

	if err.HTTPStatus != 502 {
		t.Errorf("HTTPStatus = %d, want 502", err.HTTPStatus)
	}
	if err.Code != "metrics_query_failed" {
		t.Errorf("Code = %q, want %q", err.Code, "metrics_query_failed")
	}
}

// TestNewResourceUsageQueryError_Is502 covers both failure modes
// NewResourceUsageQueryError (Story 4.3) is meant to unify: a missing
// Deployment and an unreachable metrics-server must render identically --
// same status, same code -- since both share this one constructor.
func TestNewResourceUsageQueryError_Is502(t *testing.T) {
	for _, detail := range []string{
		`deployment "catalog" not found`,
		"dial tcp 10.0.0.1:443: connect: connection refused",
	} {
		err := NewResourceUsageQueryError(detail)

		if err.HTTPStatus != 502 {
			t.Errorf("HTTPStatus = %d, want 502", err.HTTPStatus)
		}
		if err.Code != "resource_usage_query_failed" {
			t.Errorf("Code = %q, want %q", err.Code, "resource_usage_query_failed")
		}
		if !strings.Contains(err.Error(), detail) {
			t.Errorf("Error() = %q, want it to contain detail %q", err.Error(), detail)
		}
	}
}

func TestNewInvalidRateError_Is400(t *testing.T) {
	err := NewInvalidRateError(-5)

	if err.HTTPStatus != 400 {
		t.Errorf("HTTPStatus = %d, want 400", err.HTTPStatus)
	}
	if err.Code != "invalid_rate" {
		t.Errorf("Code = %q, want %q", err.Code, "invalid_rate")
	}
}

func TestNewWorkloadNotRunningError_Is400(t *testing.T) {
	err := NewWorkloadNotRunningError()

	if err.HTTPStatus != 400 {
		t.Errorf("HTTPStatus = %d, want 400", err.HTTPStatus)
	}
	if err.Code != "workload_not_running" {
		t.Errorf("Code = %q, want %q", err.Code, "workload_not_running")
	}
}

func TestNewInvalidRequestBodyError_Is400(t *testing.T) {
	err := NewInvalidRequestBodyError("unexpected EOF")

	if err.HTTPStatus != 400 {
		t.Errorf("HTTPStatus = %d, want 400", err.HTTPStatus)
	}
	if err.Code != "invalid_request_body" {
		t.Errorf("Code = %q, want %q", err.Code, "invalid_request_body")
	}
	if !strings.Contains(err.Error(), "unexpected EOF") {
		t.Errorf("Error() = %q, want it to contain the decode detail", err.Error())
	}
}

func TestNewUnknownFaultTargetError_Is404(t *testing.T) {
	err := NewUnknownFaultTargetError("postgres-catalog")

	if err.HTTPStatus != 404 {
		t.Errorf("HTTPStatus = %d, want 404", err.HTTPStatus)
	}
	if err.Code != "unknown_fault_target" {
		t.Errorf("Code = %q, want %q", err.Code, "unknown_fault_target")
	}
	if !strings.Contains(err.Error(), "postgres-catalog") {
		t.Errorf("Error() = %q, want it to name the target", err.Error())
	}
}

func TestNewInvalidFaultTypeError_Is400(t *testing.T) {
	err := NewInvalidFaultTypeError("disk-fill")

	if err.HTTPStatus != 400 {
		t.Errorf("HTTPStatus = %d, want 400", err.HTTPStatus)
	}
	if err.Code != "invalid_fault_type" {
		t.Errorf("Code = %q, want %q", err.Code, "invalid_fault_type")
	}
	if !strings.Contains(err.Error(), "disk-fill") {
		t.Errorf("Error() = %q, want it to name the fault_type", err.Error())
	}
}

func TestNewFaultAlreadyActiveError_Is409(t *testing.T) {
	err := NewFaultAlreadyActiveError("catalog")

	if err.HTTPStatus != 409 {
		t.Errorf("HTTPStatus = %d, want 409", err.HTTPStatus)
	}
	if err.Code != "fault_already_active" {
		t.Errorf("Code = %q, want %q", err.Code, "fault_already_active")
	}
	if !strings.Contains(err.Error(), "catalog") {
		t.Errorf("Error() = %q, want it to name the target", err.Error())
	}
}

func TestNewFaultApplicationError_Is502(t *testing.T) {
	err := NewFaultApplicationError("daemon unreachable")

	if err.HTTPStatus != 502 {
		t.Errorf("HTTPStatus = %d, want 502", err.HTTPStatus)
	}
	if err.Code != "fault_application_failed" {
		t.Errorf("Code = %q, want %q", err.Code, "fault_application_failed")
	}
	if !strings.Contains(err.Error(), "daemon unreachable") {
		t.Errorf("Error() = %q, want it to contain the detail", err.Error())
	}
}
