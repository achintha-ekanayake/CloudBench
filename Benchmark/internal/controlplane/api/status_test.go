package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"cloudbench/internal/controlplane/k8sclient"
)

// TestHandleLifecycleStatus_RejectsNonGet exercises only the method check:
// it must short-circuit before any Kubernetes/Helm call (which would
// otherwise require a live or configured cluster to be reachable within
// this test). NewLifecycleStatusHandler's real k8sclient.Status is safe to
// use here precisely because the method check happens first.
func TestHandleLifecycleStatus_RejectsNonGet(t *testing.T) {
	handler := NewLifecycleStatusHandler("")

	req := httptest.NewRequest(http.MethodPost, "/api/lifecycle/status", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/lifecycle/status status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

// -- newLifecycleStatusHandler (the injectable-statusFn seam) --

// TestNewLifecycleStatusHandler_RendersJSONOnSuccess covers the handler's
// success path -- calling statusFn and encoding its result as the 200 JSON
// body -- using a fake statusFunc instead of the real k8sclient.Status, so
// it needs no live/configured cluster.
func TestNewLifecycleStatusHandler_RendersJSONOnSuccess(t *testing.T) {
	want := k8sclient.StatusResult{
		State:      k8sclient.StateRunning,
		LockHeld:   false,
		Components: []k8sclient.ComponentStatus{{Name: "control-plane", Exists: true, Ready: true, ReadyReplicas: 1, DesiredReplicas: 1}},
	}
	fakeStatus := func(ctx context.Context, kubeconfigPath string) (k8sclient.StatusResult, error) {
		if kubeconfigPath != "test-kubeconfig" {
			t.Fatalf("kubeconfigPath = %q, want %q", kubeconfigPath, "test-kubeconfig")
		}
		return want, nil
	}
	handler := newLifecycleStatusHandler("test-kubeconfig", fakeStatus)

	req := httptest.NewRequest(http.MethodGet, "/api/lifecycle/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/json")
	}

	var got k8sclient.StatusResult
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if got.State != want.State {
		t.Fatalf("State = %q, want %q", got.State, want.State)
	}
	if len(got.Components) != 1 || got.Components[0].Name != "control-plane" {
		t.Fatalf("Components = %+v, want the control-plane component round-tripped", got.Components)
	}
}

// TestNewLifecycleStatusHandler_RendersTheEpisodeID pins CAP-4's episode
// id on the HTTP response itself, not just on StatusResult's marshalling:
// Story 8.9's acceptance names `GET /api/lifecycle/status` as a surface
// the new id must be readable from, and nothing else asserts the wire key
// through this handler.
func TestNewLifecycleStatusHandler_RendersTheEpisodeID(t *testing.T) {
	fakeStatus := func(context.Context, string) (k8sclient.StatusResult, error) {
		return k8sclient.StatusResult{
			State:        k8sclient.StateRunning,
			EpisodeID:    "20261030T140500Z-abcd1234",
			EpisodeSince: "2026-10-30T14:05:00Z",
		}, nil
	}
	handler := newLifecycleStatusHandler("test-kubeconfig", fakeStatus)

	req := httptest.NewRequest(http.MethodGet, "/api/lifecycle/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body["episodeId"] != "20261030T140500Z-abcd1234" {
		t.Fatalf("episodeId = %v, want the id the reset recorded", body["episodeId"])
	}
	if body["episodeSince"] != "2026-10-30T14:05:00Z" {
		t.Fatalf("episodeSince = %v, want the RFC3339 timestamp", body["episodeSince"])
	}
}

// TestNewLifecycleStatusHandler_RendersErrorEnvelopeOnFailure covers the
// handler's failure path -- statusFn erroring -- rendering it through
// writeLifecycleError rather than the 200 success path.
func TestNewLifecycleStatusHandler_RendersErrorEnvelopeOnFailure(t *testing.T) {
	fakeStatus := func(ctx context.Context, kubeconfigPath string) (k8sclient.StatusResult, error) {
		return k8sclient.StatusResult{}, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	}
	handler := newLifecycleStatusHandler("", fakeStatus)

	req := httptest.NewRequest(http.MethodGet, "/api/lifecycle/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

// -- writeLifecycleError --

func TestWriteLifecycleError_RendersLifecycleErrorEnvelope(t *testing.T) {
	rec := httptest.NewRecorder()
	writeLifecycleError(rec, k8sclient.NewLockHeldError("holder-a"))

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/json")
	}

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body.Error.Code != "lifecycle_operation_in_progress" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "lifecycle_operation_in_progress")
	}
}

func TestWriteLifecycleError_RendersInternalErrorForPlainError(t *testing.T) {
	rec := httptest.NewRecorder()
	writeLifecycleError(rec, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused"))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body.Error.Code != "internal_error" {
		t.Fatalf("Error.Code = %q, want %q", body.Error.Code, "internal_error")
	}
}
