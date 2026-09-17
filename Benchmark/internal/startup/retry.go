// Package startup holds a small retry helper shared by the domain
// services' cmd/*/main.go entrypoints (catalog, checkout, orders) for
// getting through Kubernetes' pod-startup window: a Deployment's pods and
// a StatefulSet's pods started by the same Helm install have no ordering
// guarantee relative to each other, so a dependency (Postgres/Redis/NATS)
// can still be pulling its image or initializing when a domain service's
// own container starts.
package startup

import (
	"context"
	"fmt"
	"time"
)

// StepTimeout bounds a single Retry call's own budget. Each startup step
// (connect to a dependency, prepare its schema, ensure a JetStream stream/
// consumer exists, ...) gets this full budget independently -- Retry
// derives its own fresh deadline from the parent context rather than
// consuming a shared one, so a slow first step (e.g. Postgres still
// starting) can never starve a later step (e.g. NATS) of its own fair
// chance to succeed.
const StepTimeout = 30 * time.Second

// RetryInterval is the delay between attempts within a Retry call's
// budget.
const RetryInterval = 1 * time.Second

// Retry calls attempt repeatedly, every RetryInterval, against a fresh
// StepTimeout budget of its own, until attempt succeeds or that budget
// elapses. what identifies the step in the returned error, for a
// human reading startup logs.
func Retry(parent context.Context, what string, attempt func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(parent, StepTimeout)
	defer cancel()

	var lastErr error
	for {
		if err := attempt(ctx); err == nil {
			return nil
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s: not ready within %s: %w", what, StepTimeout, lastErr)
		case <-time.After(RetryInterval):
		}
	}
}
