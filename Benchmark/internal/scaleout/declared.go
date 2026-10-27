package scaleout

import (
	"bytes"
	"encoding/json"
	"time"
)

// DeclaredLine mirrors internal/warmup's unexported stageLine. The field
// set is deliberately identical -- ts, service, pod, stage, source and
// capacity_factor -- because the two halves have to agree on one spelling
// per field and the writer's own type cannot be imported.
//
// warmup.go:708 and deferred-work.md both left the parser-facing field set
// for this story to settle as the consumer. Settled: these six fields are
// everything this recorder needs. The dial's free-form `detail` is carried
// through verbatim but never parsed, and the structured sub-detail that
// ledger entry proposes (startup delay, per-knob ramp bounds, points
// crossed) is **not** needed here -- this story records the declared
// transition as a point in time beside the measured one, and the overlay
// of the dial's *configured curve* against the measured curve is Story
// 8.7's, which supplies that curve. Adding fields now to satisfy a
// consumer that does not exist yet would be guessing, which is what that
// entry asked this story to avoid.
type DeclaredLine struct {
	TS       string             `json:"ts"`
	Service  string             `json:"service"`
	Pod      string             `json:"pod"`
	Stage    string             `json:"stage"`
	Source   string             `json:"source"`
	Capacity map[string]float64 `json:"capacity_factor"`
	Detail   string             `json:"detail,omitempty"`
}

// parseDeclaredLines extracts the dial's stage lines from a pod's log
// stream. The domain services otherwise log with log.Printf, so any line
// that is not a JSON object carrying a stage is skipped rather than
// treated as corruption -- the dial's lines are deliberately the only
// JSON a service writes, and that is how they are recognised.
func parseDeclaredLines(raw []byte) []DeclaredLine {
	var lines []DeclaredLine
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var parsed DeclaredLine
		if err := json.Unmarshal(line, &parsed); err != nil {
			continue
		}
		if parsed.Stage == "" || parsed.Source == "" {
			continue
		}
		lines = append(lines, parsed)
	}
	return lines
}

// declaredAt parses a line's RFC3339 timestamp, reporting whether it was
// usable. A line whose ts cannot be parsed is still worth recording, but
// its run-relative position is not invented.
func declaredAt(line DeclaredLine) (time.Time, bool) {
	ts, err := time.Parse(time.RFC3339, line.TS)
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}
