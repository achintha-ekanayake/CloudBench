package httpserver

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHealthHandler_Get(t *testing.T) {
	handler := NewHealthHandler()

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/json")
	}
}

func TestHealthHandler_RejectsNonGet(t *testing.T) {
	handler := NewHealthHandler()

	req := httptest.NewRequest(http.MethodPost, "/healthz", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestHealthHandler_UnknownPath(t *testing.T) {
	handler := NewHealthHandler()

	req := httptest.NewRequest(http.MethodGet, "/nope", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /nope status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestServe_ShutsDownGracefullyOnContextCancel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, NewHealthHandler(), 5*time.Second)
	}()

	resp, err := http.Get("http://" + ln.Addr().String() + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve() error = %v, want nil after graceful shutdown", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve() did not return after context cancellation")
	}
}

// TestServe_ReturnsPromptlyWhenServerFailsBeforeContextCancelled is the
// regression test for the bug this package's Serve fixes relative to the
// earlier per-binary copies: if srv.Serve fails on its own (e.g. the
// listener breaks) before ctx is ever cancelled, Serve must return
// immediately rather than blocking forever on <-ctx.Done(). In Kubernetes,
// a process that hangs like that looks like "Running", not
// "CrashLoopBackOff" -- the restart policy never kicks in.
func TestServe_ReturnsPromptlyWhenServerFailsBeforeContextCancelled(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	// Close the raw listener before Serve gets to use it, so srv.Serve
	// fails immediately with something other than http.ErrServerClosed
	// (which is only returned after Shutdown/Close is called on the
	// *http.Server* itself, not the underlying listener).
	if err := ln.Close(); err != nil {
		t.Fatalf("failed to close listener: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		// ctx is never cancelled here -- if Serve incorrectly waits on
		// ctx.Done() before checking whether the server already failed,
		// this call hangs until the test's own timeout below fires.
		done <- Serve(context.Background(), ln, NewHealthHandler(), time.Second)
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Serve() error = nil, want the underlying listener failure to propagate")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve() did not return promptly after the server failed on its own -- it appears to be blocking on ctx.Done()")
	}
}
