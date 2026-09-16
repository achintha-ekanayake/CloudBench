package main

import (
	"testing"
)

// The health handler and serve loop themselves are tested once, at their
// source, in internal/httpserver -- see TestHealthHandler_Get,
// TestServe_ShutsDownGracefullyOnContextCancel, and
// TestServe_ReturnsPromptlyWhenServerFailsBeforeContextCancelled there.
// run's own responsibility (flag parsing, binding the listener) is
// covered by the two tests below.

func TestRun_RejectsTrailingArgs(t *testing.T) {
	err := run([]string{"--addr", ":0", "unexpected"})
	if err == nil {
		t.Fatal(`run(["--addr", ":0", "unexpected"]) error = nil, want an error for the trailing argument`)
	}
}

func TestRun_InvalidAddr(t *testing.T) {
	err := run([]string{"--addr", "not-a-valid-addr"})
	if err == nil {
		t.Fatal(`run(["--addr", "not-a-valid-addr"]) error = nil, want a listen error`)
	}
}
