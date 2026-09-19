// Package api holds the control-plane's HTTP handlers for the Standard's
// five interfaces (Metadata, Metrics, Workload, Lifecycle, Fault), per
// AD-2.
//
// Story 1.3 adds this package's first real handler, status.go's
// GET /api/lifecycle/status (Lifecycle's status()). `serve`'s plain
// health/readiness endpoint still lives in the neutral
// cloudbench/internal/httpserver package instead (shared with `frontend`,
// which cannot depend on this package). Story 6.3 (Fault's status()) added
// the last of the Standard's five interfaces' handlers.
package api
