package scaleoutreport

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The committed real runs are the fixtures that matter. SPEC-autoscaler-
// readiness decided this story needs no live cluster because
// Benchmark/calibration/runs/ holds 48 real recordings; the dial-on scale
// run below is the one validated against the dial (Story 8.7, Finding 25)
// and carries every row type at once -- seeded references, a measured
// warmed verdict and the dial's own declared markers.
const (
	realRunDir     = "../../calibration/runs/20261028T220226Z-go-scale-r1"
	realThresholds = "../../calibration/thresholds/go.yaml"
	// realWarmedPod is the pod that scaled in during that run, and
	// realRecordedGap is the Ready-to-warmed gap its events file records
	// (467.011537258 - 66.278075754). The sensitivity view's centre point
	// has to land on this figure, which is the story's own acceptance
	// criterion, and it is written out here rather than read from the file
	// so the test cannot agree with the file by reading the same bug
	// twice.
	realWarmedPod   = "catalog-6cfbdd87bf-mhgzq"
	realRecordedGap = 400.733461504
	// realBootstrapDir is a single-pod run: no scale-out, no seeding, and
	// a pod the run ends on while it is still ready-warming.
	realBootstrapDir = "../../calibration/runs/20261027T170710Z-go-bootstrap-r1"
)

// loadRealRun loads the validated dial-on scale run.
func loadRealRun(t *testing.T) *Run {
	t.Helper()
	events, samples, err := ResolveRunDir(realRunDir)
	if err != nil {
		t.Fatalf("resolve %s: %v", realRunDir, err)
	}
	run, err := LoadRun(events, samples)
	if err != nil {
		t.Fatalf("load %s: %v", realRunDir, err)
	}
	return run
}

// writeRun writes a synthetic pair of files and returns their paths. The
// synthetic fixtures exist for the states no committed run contains -- a
// `pod-gone` close-out, an unscrapable tick, a file naming two services.
func writeRun(t *testing.T, events, samples string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "scaleout-events-catalog-20261031T000000Z.jsonl")
	samplesPath := filepath.Join(dir, "scaleout-samples-catalog-20261031T000000Z.jsonl")
	if err := os.WriteFile(eventsPath, []byte(events), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(samplesPath, []byte(samples), 0o600); err != nil {
		t.Fatal(err)
	}
	return eventsPath, samplesPath
}

// event builds one events-file line. Written as a format string rather
// than by marshalling scaleout.EventRow so a test asserts against the
// wire format a real recorder wrote, not against this package's own
// reading of the struct.
func event(pod, name, stage, source string, seconds, resolution float64) string {
	return jsonLine(`{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"%s","event":"%s","stage":"%s","source":"%s","seconds_since_start":%v,"timestamp_resolution_seconds":%v,"ref_p95_latency_ms":0,"ref_served_rate_per_cpu":0}`,
		pod, name, stage, source, seconds, resolution)
}

// sample builds one samples-file line. ratePerCPU of -1 is the "not
// derivable at this tick" sentinel, and errText non-empty marks an
// unscrapable tick.
func sample(pod string, seconds, rate, cores, ratePerCPU, p95 float64, stage, errText string) string {
	if errText != "" {
		return jsonLine(`{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"%s","seconds_since_start":%v,"request_count":0,"cpu_seconds":0,"served_rate":-1,"cpu_cores":-1,"served_rate_per_cpu":-1,"p95_latency_ms":-1,"stage":"%s","source":"measured","error":"%s"}`,
			pod, seconds, stage, errText)
	}
	return jsonLine(`{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"%s","seconds_since_start":%v,"request_count":100,"cpu_seconds":1,"served_rate":%v,"cpu_cores":%v,"served_rate_per_cpu":%v,"p95_latency_ms":%v,"stage":"%s","source":"measured"}`,
		pod, seconds, rate, cores, ratePerCPU, p95, stage)
}

func jsonLine(format string, args ...any) string {
	return fmt.Sprintf(format, args...) + "\n"
}

// sampleRound builds one samples-file line carrying a round index, for the
// recordings made since `SampleRow.RoundIndex` existed. `sample` above
// deliberately omits it and stays the LEGACY fixture: the 46 committed
// runs carry no index, so the write-order path needs fixtures too.
func sampleRound(round int, pod string, seconds, rate, cores, ratePerCPU, p95 float64, stage, errText string) string {
	if errText != "" {
		return jsonLine(`{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"%s","seconds_since_start":%v,"round_index":%d,"request_count":0,"cpu_seconds":0,"served_rate":-1,"cpu_cores":-1,"served_rate_per_cpu":-1,"p95_latency_ms":-1,"stage":"%s","source":"measured","error":"%s"}`,
			pod, seconds, round, stage, errText)
	}
	return jsonLine(`{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"%s","seconds_since_start":%v,"round_index":%d,"request_count":100,"cpu_seconds":1,"served_rate":%v,"cpu_cores":%v,"served_rate_per_cpu":%v,"p95_latency_ms":%v,"stage":"%s","source":"measured"}`,
		pod, seconds, round, rate, cores, ratePerCPU, p95, stage)
}
