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
	err := NewNotDeployedError(`release "cloudbench-benchmark" not found`)

	if err.HTTPStatus != 404 {
		t.Errorf("HTTPStatus = %d, want 404", err.HTTPStatus)
	}
	if err.Code != "not_deployed" {
		t.Errorf("Code = %q, want %q", err.Code, "not_deployed")
	}
}
