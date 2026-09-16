// Package api will hold the control-plane's HTTP handlers for the
// Standard's five interfaces (Metadata, Metrics, Workload, Lifecycle,
// Fault), per AD-2.
//
// It is an empty placeholder as of Story 1.2: no handlers are implemented
// here yet -- `serve`'s health/readiness endpoint lives in the neutral
// cloudbench/internal/httpserver package instead (shared with `frontend`,
// which cannot depend on this package). Story 1.3+ adds the Standard's
// interface handlers here.
package api
