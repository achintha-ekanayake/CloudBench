package scaleout

import (
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// SourceMeasured is this tool's own authority marker, the counterpart to
// internal/warmup's SourceDeclared. AD-24 requires a declared marker from
// the dial to be distinguished from a measured judgement "by its own field
// rather than by a second enum", and this is that field's value here --
// every row this package writes is measured, because measurement is the
// only thing this package does.
const SourceMeasured = "measured"

// SourceAssumedPreWindow marks the one row this package writes that is not
// measured: a pod recorded as warm because it was already serving before
// the run began. It is a third value rather than a reuse of SourceMeasured
// for the reason EventNeverWarmed gives below -- a consumer filtering on
// `source == "measured"` is asking for observations, and an assumption
// must fall out of that filter rather than hide inside it.
const SourceAssumedPreWindow = "assumed-pre-window"

// The five events CAP-3 requires, spelled once here so the recorder and any
// reader agree. EventWarmed is the only one this tool decides itself; the
// other four are read from the Kubernetes API.
const (
	EventCreated           = "created"
	EventScheduled         = "scheduled"
	EventContainersStarted = "containers-started"
	EventReady             = "ready"
	EventWarmed            = "warmed"
	// EventNeverWarmed is written for a pod the run ended on while it was
	// still ready-warming. It is deliberately NOT EventWarmed with a
	// ready-warming stage: a consumer counting `event == "warmed" &&
	// source == "measured"` -- the obvious query, and the one
	// internal/scaleoutreport does make -- would otherwise count
	// never-warmed pods as warmed, with only English prose in `detail` to
	// say otherwise.
	EventNeverWarmed = "never-warmed"
	// EventDialStarted is the dial's own declared `ready-warming` line,
	// which is emitted when the dial starts and is a different instant and
	// a different meaning from the pod's Ready condition. Pairing it onto
	// EventReady would invite a comparison between two unrelated moments.
	EventDialStarted = "dial-started"
	// EventPodGone is written when a pod observed earlier in the run is no
	// longer present -- a scale-down, an eviction, a restart. Without it a
	// disappearance is indistinguishable from "never warmed".
	EventPodGone = "pod-gone"
	// EventWarmAtStart is written for a pod that was already serving
	// before the run began and is therefore treated as warm from the
	// first tick, so it can act as the load-matched reference a scale-out
	// verdict needs (Options.SeedPreWindowWarm). It is deliberately NOT
	// EventWarmed with source assumed-pre-window, for the same reason
	// EventNeverWarmed is not EventWarmed with a ready-warming stage: the
	// obvious consumer query is on the event name, and a reference pod is
	// not a warming transition -- it has no Ready-to-warmed gap to report
	// and must never contribute one.
	EventWarmAtStart = "warm-at-start"
)

// EventRow is one pod reaching one stage: the machine-readable row per pod
// per event CAP-3 asks for.
//
// Conditions carries the operator's declared condition names (image cached
// or cold, node load, how many pods started at once) verbatim. They are
// declared rather than measured on purpose: node load and image-cache state
// have no honest reading from inside this tool, and inventing one would be
// exactly the kind of made-up figure this spec forbids.
type EventRow struct {
	TS      string `json:"ts"`
	Service string `json:"service"`
	Pod     string `json:"pod"`
	// Event names the specific transition; Stage is the AD-24 stage it
	// belongs to. CAP-3 requires five events (created, scheduled,
	// containers-started, Ready, warmed) while AD-24 permits exactly four
	// stages and forbids a fifth, so `containers-started` rides inside
	// `starting` as sub-detail -- the same treatment AD-24 gives the dial's
	// own ramp detail. Collapsing the two would have meant either losing an
	// event or inventing a stage.
	Event      string   `json:"event"`
	Stage      string   `json:"stage"`
	Source     string   `json:"source"`
	Conditions []string `json:"conditions,omitempty"`
	// SecondsSinceStart is measured from the run's own start, so two runs
	// are comparable without aligning their wall clocks.
	SecondsSinceStart float64 `json:"seconds_since_start"`
	// TimestampResolutionSeconds states how precisely TS is known: one
	// second for the four events read from the Kubernetes API (metav1.Time
	// marshals to RFC3339 whole seconds), and one sampling interval for the
	// warmed verdict, which is only ever observed on a tick. Carried in the
	// row rather than in a README because a reader computing a
	// Ready-to-warmed gap of "2s" needs to know it on sight.
	TimestampResolutionSeconds float64 `json:"timestamp_resolution_seconds"`
	// Authority and the reference figures are present on measured warm/
	// ready-warming rows and say what the verdict was compared against.
	// Authority and the reference figures say what a measured verdict was
	// compared against. No omitempty: a reference figure of exactly 0 is a
	// fact about the comparison, and dropping the key would make it
	// indistinguishable from a row that never carried one.
	Authority           string  `json:"authority,omitempty"`
	RefP95LatencyMs     float64 `json:"ref_p95_latency_ms"`
	RefServedRatePerCPU float64 `json:"ref_served_rate_per_cpu"`
	// CapacityFactor is the dial's own per-knob capacity on a declared row,
	// carried through from its stage line. It is the only machine-readable
	// number those lines hold, so dropping it would mean re-recording
	// every run to get it back.
	//
	// It has NO consumer today, and this comment said it was Story 8.12's
	// capacity-curve view's until 2026-10-31. That view -- the dial's
	// configured curve drawn against the measured one -- was split out of
	// Story 8.12 at its scope gate and is tracked in
	// _bmad-output/implementation-artifacts/deferred-work.md;
	// internal/scaleoutreport plots the three raw per-pod figures from the
	// sample file and reads this field not at all. The field is kept for
	// that deferred consumer, which is a reason to retain it and not a
	// claim that anything reads it.
	CapacityFactor map[string]float64 `json:"capacity_factor,omitempty"`
	Detail         string             `json:"detail,omitempty"`
}

// SampleRow is one pod's raw observation at one tick. This is the series
// CAP-3 requires be kept so thresholds can be re-applied offline, so it
// carries the raw cumulative counters alongside the derived figures: a
// reader who disagrees with the epsilons can recompute every verdict from
// these rows alone, without the cluster and without this tool.
type SampleRow struct {
	TS                string  `json:"ts"`
	Service           string  `json:"service"`
	Pod               string  `json:"pod"`
	SecondsSinceStart float64 `json:"seconds_since_start"`
	// RoundIndex is the 1-based index of the recorder tick that produced
	// this row. It advances once per tick that reaches its judgement --
	// INCLUDING a tick in which no pod was Ready, which writes no rows at
	// all. A gap in this sequence is therefore the only trace such a tick
	// leaves, and an offline reader needs it: that tick resets every warm
	// streak live, so a reader that cannot see it replays a different run
	// (epic-8 retrospective F-9 mechanism 1).
	//
	// **0 means absent.** Rows written before this field existed decode to
	// 0, and every committed recording is such rows: 48 of them, the 46
	// under calibration/runs plus the 2 under trace-replay/runs. A reader
	// groups on this index when it is >= 1 and falls back to the
	// write-order rule otherwise. 1-based exists precisely so that
	// fallback needs no second "has index" field -- which would be a
	// second thing to keep in sync here and in the Python tools that read
	// these rows.
	RoundIndex int `json:"round_index,omitempty"`
	// RequestCount and CPUSeconds are the raw cumulative counters exactly
	// as scraped. A genuine 0 here means the counter read 0.
	RequestCount float64 `json:"request_count"`
	CPUSeconds   float64 `json:"cpu_seconds"`
	// The four derived figures below share one sentinel convention, stated
	// here because this file is the artifact an offline reader re-applies
	// thresholds to and must not have to infer it: **-1 means "not
	// derivable at this tick"** -- no second scrape to difference against
	// yet, a gap in the series, or a counter reset -- while 0 means a
	// measured zero. Mixing the two (leaving them at 0 when underivable)
	// would make a pod that served nothing indistinguishable from a pod
	// that could not be read, and both re-derive to "not warm" for
	// different reasons.
	ServedRate       float64 `json:"served_rate"`
	CPUCores         float64 `json:"cpu_cores"`
	ServedRatePerCPU float64 `json:"served_rate_per_cpu"`
	P95LatencyMs     float64 `json:"p95_latency_ms"`
	// P95Trace is the quantile's own inputs (Story 10.4b). Omitted when
	// absent, which keeps older sample files readable: they carry no
	// `p95_trace` key and a reader sees nil, not a zero.
	P95Trace   *QuantileTrace `json:"p95_trace,omitempty"`
	Stage      string         `json:"stage"`
	Source     string         `json:"source"`
	Conditions []string       `json:"conditions,omitempty"`
	// Error is set when this pod could not be scraped at this tick. The row
	// is still written: a gap is evidence, and an offline reader must be
	// able to see that a verdict had no sample to stand on rather than
	// inferring it from a missing line.
	Error string `json:"error,omitempty"`
}

// Writer appends rows to the two JSONL streams, one JSON object per line.
//
// Every row is flushed as it is written rather than buffered to the end of
// the run: a run that is interrupted -- and a long calibration run is
// interrupted often -- must still leave a file that parses to its last
// complete line.
type Writer struct {
	events  *json.Encoder
	samples *json.Encoder
}

// NewWriter wires the two streams. Callers own closing the underlying
// files.
func NewWriter(events, samples io.Writer) *Writer {
	return &Writer{events: json.NewEncoder(events), samples: json.NewEncoder(samples)}
}

// WriteEvent appends one event row.
func (w *Writer) WriteEvent(row EventRow) error {
	if err := w.events.Encode(row); err != nil {
		return fmt.Errorf("write event row for pod %q: %w", row.Pod, err)
	}
	return nil
}

// WriteSample appends one sample row.
func (w *Writer) WriteSample(row SampleRow) error {
	if err := w.samples.Encode(row); err != nil {
		return fmt.Errorf("write sample row for pod %q: %w", row.Pod, err)
	}
	return nil
}

// rfc3339 formats t the way every timestamp in this project is written
// (ARCHITECTURE-SPINE.md's Consistency Conventions: RFC3339 UTC).
func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }
