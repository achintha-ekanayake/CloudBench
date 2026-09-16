// Package helmchart embeds the cloudbench-benchmark Helm chart into the
// control-plane binary at build time, so `deploy()` can load it regardless
// of the operator's current working directory when invoking the CLI (no
// dependency on a relative path or a chart being fetched separately).
package helmchart

import "embed"

// ChartFS holds every file under the cloudbench-benchmark chart directory,
// rooted at ChartDir.
//
//go:embed all:cloudbench-benchmark
var ChartFS embed.FS

// ChartDir is ChartFS's top-level directory name -- the chart root, stripped
// as a prefix when converting ChartFS entries into Helm's in-memory chart
// file list (see k8sclient/deploy.go's loadEmbeddedChart).
const ChartDir = "cloudbench-benchmark"
