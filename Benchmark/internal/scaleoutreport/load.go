// Package scaleoutreport renders one scale-out recording -- the two JSONL
// files cmd/scaleout-recorder writes -- as a single self-contained HTML
// page (SPEC-autoscaler-readiness CAP-3: the measurement must be readable
// "as a timeline").
//
// It is presentation over files that already exist. It never calls a
// cluster, never recomputes a capacity normalisation, a preset or a
// tolerance this repository computes elsewhere, and never forms a
// pass/fail judgement of its own. The one thing it does compute is the
// Ready-to-warmed gap as a function of the warmed thresholds, which CAP-3
// asks for and which only exists by re-judging -- and that re-judgement
// goes through internal/warmjudge, the one implementation AD-24 permits,
// fed the very figures the recorder fed it. See sensitivity.go.
package scaleoutreport

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"

	"cloudbench/internal/scaleout"
)

// maxLineBytes bounds one JSONL line. The recorder writes one compact JSON
// object per line, the largest of which (a sample row carrying every
// condition name) is a few kilobytes; a megabyte is three orders of
// magnitude of headroom and still refuses a file that is not line-oriented
// at all, which bufio.Scanner would otherwise report as the misleading
// "token too long" at some arbitrary offset.
const maxLineBytes = 1 << 20

// Round is one tick of the sample file: the rows the recorder wrote for
// that observation, and the latest instant any of them was read at.
//
// Rounds are recovered from the round index each row carries
// (`SampleRow.RoundIndex`, 1-based). Recordings made before that field
// existed carry none and fall back to the write-order rule: the recorder
// writes each tick's rows in SORTED pod order (recorder.go's
// sortedRowKeys) and writes each pod at most once per tick, so within one
// tick the pod name strictly increases and a row whose pod does not
// increase is a tick boundary. That rule is necessary but not sufficient
// -- see groupRounds for the ticks it merges and the cross-check it now
// serves as. Grouping on the RFC3339 `ts` is wrong either way: it would
// merge two ticks that landed inside one second and split one tick that
// straddled a second boundary.
//
// A round with no rows is a real tick: one in which no pod was Ready, so
// the recorder wrote nothing for it while still judging it -- which resets
// every warm streak. Such a tick is recovered from the GAP it leaves in
// the index sequence (see reconstructEmptyRounds), because the replay has
// to reset the same streaks the live run did (epic-8 retrospective F-9
// mechanism 1).
//
// The weaker rule "a pod REPEATS" is not enough, and the case it misses is
// the defining one for a scale-out: a pod joining mid-run whose name sorts
// before a surviving pod. Ticks {b,c} then {a,b,c} are written b,c,a,b,c,
// where no pod repeats until the second b -- so the newcomer `a` would be
// absorbed into the first round, taking its clock with it, and the second
// round would be missing it entirely. Pod name suffixes are random, so
// that is roughly half of all added pods.
type Round struct {
	Rows []scaleout.SampleRow
	// ClockSeconds is the greatest seconds_since_start in the round. It is
	// the closest recoverable stand-in for the recorder's own clock at the
	// moment it judged this round: the recorder reads that clock *after*
	// scraping every pod, so the true instant is a few milliseconds later
	// than the last row's. sensitivity.go quotes the residual rather than
	// hiding it.
	//
	// For a reconstructed empty round there is no row to read it from, so
	// it is interpolated from the previous round's clock and the STAMPED
	// interval. Nothing is judged warm on an empty round -- an empty
	// sample map latches nothing -- so this value never reaches a reported
	// gap; it exists to keep the sequence monotonic.
	ClockSeconds float64
	// Index is the recorder tick this round came from, 1-based, or 0 for a
	// recording that carries no index.
	Index int
}

// Run is one recording: both files, parsed, plus what can be read off them
// about the run as a whole.
type Run struct {
	EventsPath  string
	SamplesPath string

	Events  []scaleout.EventRow
	Samples []scaleout.SampleRow
	Rounds  []Round

	Service    string
	Conditions []string
	// ConditionsVary is set when not every row carries the same condition
	// names. It is surfaced on the page rather than resolved here: a
	// recording whose conditions changed under it is a fact about the run.
	ConditionsVary bool

	Pods []string
	// Start is the run's own t=0, recovered from any row as
	// ts - seconds_since_start. Every figure on the page is quoted against
	// it, so two runs are comparable without aligning wall clocks.
	Start time.Time

	// IntervalSeconds is the sampling cadence used for the offline replay
	// and quoted beside every gap. IntervalSource names where it came from
	// and IntervalNote states any disagreement between the two readings.
	IntervalSeconds float64
	IntervalSource  string
	IntervalNote    string
	// RoundSource names which rule recovered the ticks, so the page never
	// leaves a reader guessing which one a given recording got.
	RoundSource string
	// EmptyRounds counts the ticks recovered from gaps in the index
	// sequence -- ticks in which no pod was Ready. They are rounds for
	// judging purposes and carry no rows.
	EmptyRounds      int
	DerivedInterval  float64
	StampedInterval  float64
	StampedFromEvent string
}

// LoadRun reads both files strictly and assembles everything the views
// need. Any defect refuses the whole run by file and line: a report is
// read as evidence, and half a run rendered without comment is worse than
// no report at all.
func LoadRun(eventsPath, samplesPath string) (*Run, error) {
	events, err := LoadEvents(eventsPath)
	if err != nil {
		return nil, err
	}
	samples, err := LoadSamples(samplesPath)
	if err != nil {
		return nil, err
	}

	run := &Run{
		EventsPath:  eventsPath,
		SamplesPath: samplesPath,
		Events:      events,
		Samples:     samples,
	}
	if err := run.summarise(); err != nil {
		return nil, err
	}
	return run, nil
}

// LoadEvents reads the events file. Every line must parse into
// scaleout.EventRow with no field left over, which is also what stops the
// two files being swapped on the command line: a sample row carries
// request_count, an event row carries event, and neither type will accept
// the other's keys.
func LoadEvents(path string) ([]scaleout.EventRow, error) {
	rows, err := decodeLines(path, func(dec *json.Decoder) (scaleout.EventRow, error) {
		var row scaleout.EventRow
		err := dec.Decode(&row)
		return row, err
	})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		// An empty events file is not an empty run: the recorder writes a
		// close-out row for every pod it ever saw, so a file with no rows
		// means the recording never started or the file is not the one it
		// was taken for.
		return nil, fmt.Errorf("events file %q is empty: a recording always writes at least one event row per pod it observed", path)
	}
	for i, row := range rows {
		if err := validateEvent(row); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, i+1, err)
		}
	}
	return rows, nil
}

// LoadSamples reads the raw per-pod series.
func LoadSamples(path string) ([]scaleout.SampleRow, error) {
	rows, err := decodeLines(path, func(dec *json.Decoder) (scaleout.SampleRow, error) {
		var row scaleout.SampleRow
		err := dec.Decode(&row)
		return row, err
	})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("samples file %q is empty: there is no series to render and no round to replay thresholds over", path)
	}
	for i, row := range rows {
		if err := validateSample(row); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, i+1, err)
		}
	}
	return rows, nil
}

// decodeLines is the strict reader both files share: one JSON object per
// line, unknown fields refused, the offending line named.
func decodeLines[T any](path string, decode func(*json.Decoder) (T, error)) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	defer f.Close()

	var rows []T
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	line := 0
	for scanner.Scan() {
		line++
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			// A trailing newline is not a defect; a blank line in the
			// middle of a file is not evidence of anything either, and
			// refusing it would reject a file an editor touched.
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		row, err := decode(dec)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: parse row: %w", path, line, err)
		}
		// A line carrying a second JSON value is not one row per line.
		if _, err := dec.Token(); err != io.EOF {
			return nil, fmt.Errorf("%s:%d: trailing content after the row: each line must hold exactly one JSON object", path, line)
		}
		rows = append(rows, row)
	}
	if err := scanner.Err(); err != nil {
		// The line AFTER the last one read successfully is the one at
		// fault, and it is named here for the same reason every other
		// defect in this function is: bufio reports the overlong-line case
		// as a bare "token too long" with no position, which is the one
		// message in this reader that would leave a reader hunting.
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, fmt.Errorf("%s:%d: line is longer than the %d-byte maxLineBytes limit: this reader expects one compact JSON object per line", path, line+1, maxLineBytes)
		}
		return nil, fmt.Errorf("%s:%d: read: %w", path, line+1, err)
	}
	return rows, nil
}

func validateEvent(row scaleout.EventRow) error {
	if row.Pod == "" {
		return fmt.Errorf("pod is empty")
	}
	if row.Event == "" {
		return fmt.Errorf("event is empty: every row names the transition it records")
	}
	if row.Source == "" {
		return fmt.Errorf("source is empty: a measured verdict and the dial's declared marker are told apart by this field alone (AD-24)")
	}
	if _, err := time.Parse(time.RFC3339, row.TS); err != nil {
		return fmt.Errorf("ts %q is not RFC3339: %w", row.TS, err)
	}
	return nil
}

func validateSample(row scaleout.SampleRow) error {
	if row.Pod == "" {
		return fmt.Errorf("pod is empty")
	}
	if _, err := time.Parse(time.RFC3339, row.TS); err != nil {
		return fmt.Errorf("ts %q is not RFC3339: %w", row.TS, err)
	}
	// A negative index is neither a tick number nor the absent-field 0,
	// and groupRounds counts stamped rows as `>= 1`, so without this a
	// file of negative indices would load silently down the legacy path
	// while the page asserted it carries no round index at all.
	if row.RoundIndex < 0 {
		return fmt.Errorf("round_index is %d: a tick index is 1-based, and 0 means the row predates the field", row.RoundIndex)
	}
	return nil
}

// summarise fills in everything that is a property of the run rather than
// of one row.
func (r *Run) summarise() error {
	if err := r.resolveService(); err != nil {
		return err
	}
	r.resolveConditions()
	r.resolvePods()
	if err := r.resolveStart(); err != nil {
		return err
	}
	// Order is load-bearing. groupRounds produces only the ROWS-BEARING
	// rounds; resolveInterval reads its derived cadence off those, keeping
	// that reading independent of the stamped one; only then are the empty
	// ticks reconstructed, which needs the stamped interval to clock them.
	// Reconstructing before resolveInterval would feed interpolated clocks
	// back into the derived median, so the two cadence readings would
	// agree by construction and the disagreement note -- the cross-check
	// guarding F-9 mechanism 2 -- would silently stop being a check.
	if err := r.groupRounds(); err != nil {
		return err
	}
	r.resolveInterval()
	r.reconstructEmptyRounds()
	return nil
}

// resolveService refuses a file holding more than one service. One run per
// page is a rule, not a preference: pooling two runs' pods into one
// timeline would put two different scale-outs on one axis and invite a
// comparison neither run was recorded to support.
func (r *Run) resolveService() error {
	seen := map[string]bool{}
	for _, row := range r.Events {
		seen[row.Service] = true
	}
	for _, row := range r.Samples {
		seen[row.Service] = true
	}
	names := sortedKeys(seen)
	if len(names) > 1 {
		return fmt.Errorf("%q and %q name %d services (%v): this report renders one run, and pooling two would put two scale-outs on one axis", r.EventsPath, r.SamplesPath, len(names), names)
	}
	r.Service = names[0]
	return nil
}

func (r *Run) resolveConditions() {
	first := true
	for _, row := range r.Events {
		if first {
			r.Conditions, first = row.Conditions, false
			continue
		}
		if !sameStrings(r.Conditions, row.Conditions) {
			r.ConditionsVary = true
		}
	}
}

func (r *Run) resolvePods() {
	seen := map[string]bool{}
	for _, row := range r.Events {
		seen[row.Pod] = true
	}
	for _, row := range r.Samples {
		seen[row.Pod] = true
	}
	r.Pods = sortedKeys(seen)
}

// resolveStart recovers the run's t=0 from any row: every row carries both
// its wall clock and its offset from the start, so the difference is the
// start. Taken from the first sample row because sample timestamps are the
// recorder's own clock, while an event row may carry the Kubernetes API's
// whole-second timestamp or the dial's.
func (r *Run) resolveStart() error {
	ts, err := time.Parse(time.RFC3339, r.Samples[0].TS)
	if err != nil {
		return fmt.Errorf("%s:1: ts %q is not RFC3339: %w", r.SamplesPath, r.Samples[0].TS, err)
	}
	r.Start = ts.Add(-time.Duration(r.Samples[0].SecondsSinceStart * float64(time.Second)))
	return nil
}

// groupRounds recovers the rows-bearing ticks, preferring the stamped
// round index and falling back to the write-order rule for a recording
// made before that field existed.
//
// The two rules are not equals, and the asymmetry is what makes the
// cross-check sound. Within one tick the recorder writes each pod at most
// once in sorted order, so a pod name never decreases inside a true tick:
// the write-order rule therefore never SPLITS a true tick, it can only
// fail to cut and MERGE two of them. That is exactly F-11 -- two
// consecutive ticks whose Ready pod sets are name-order-disjoint, `aaa`
// then `zzz`, read as one strictly increasing run.
//
// So a pod-order round spanning several index rounds is the index being
// right, not a disagreement, and it is not an error. The corruption
// signal is the other direction: a pod name that does not increase INSIDE
// one index round means the same pod was written twice in a tick, or the
// rows are not in the order the format promises. Then the file is not what
// its rows say it is, and the load fails rather than noting it on a page.
func (r *Run) groupRounds() error {
	stamped := 0
	for _, row := range r.Samples {
		if row.RoundIndex >= 1 {
			stamped++
		}
	}
	switch {
	case stamped == 0:
		r.groupRoundsByWriteOrder()
		// The caveat travels with the rule, because this is the path every
		// archived run takes and the merge it can hide shifts warm streaks
		// and Ready-to-warmed gaps while the page still looks right.
		r.RoundSource = "the write-order rule: this recording carries no round index, so its ticks are cut wherever a pod name stops strictly increasing. That rule cannot separate two consecutive ticks whose Ready pod sets are name-order-disjoint, so such a pair reads here as one tick (epic-8 retrospective F-11); recordings carrying a round index are not affected"
		return nil
	case stamped != len(r.Samples):
		// Half-stamped cannot come from one recorder run, and guessing
		// which half to trust would be inventing a third rule. The first
		// row that breaks the pattern is named, because this loader's
		// contract is to refuse by file and row rather than by file alone.
		odd, oddIndex := 0, 0
		for i, row := range r.Samples {
			if (row.RoundIndex >= 1) != (r.Samples[0].RoundIndex >= 1) {
				odd, oddIndex = i+1, row.RoundIndex
				break
			}
		}
		return fmt.Errorf("%s: row %d carries round_index %d while %d of %d rows disagree with it, so which rule recovers this file's ticks cannot be decided; a recording is written by one recorder and is either wholly stamped or wholly unstamped",
			r.SamplesPath, odd, oddIndex, stamped, len(r.Samples))
	}

	for i, row := range r.Samples {
		last := len(r.Rounds) - 1
		if last >= 0 && r.Rounds[last].Index == row.RoundIndex {
			prev := r.Rounds[last].Rows[len(r.Rounds[last].Rows)-1]
			if row.Pod <= prev.Pod {
				return fmt.Errorf("%s:%d: round %d holds pod %q after %q, which does not strictly increase: the recorder writes each pod at most once per tick in sorted order, so this file is not what its rows say it is",
					r.SamplesPath, i+1, row.RoundIndex, row.Pod, prev.Pod)
			}
			r.Rounds[last].Rows = append(r.Rounds[last].Rows, row)
			if row.SecondsSinceStart > r.Rounds[last].ClockSeconds {
				r.Rounds[last].ClockSeconds = row.SecondsSinceStart
			}
			continue
		}
		if last >= 0 && row.RoundIndex <= r.Rounds[last].Index {
			return fmt.Errorf("%s:%d: round index %d appears after %d, so the indices do not advance through the file and its ticks cannot be ordered by them",
				r.SamplesPath, i+1, row.RoundIndex, r.Rounds[last].Index)
		}
		r.Rounds = append(r.Rounds, Round{
			Rows:         []scaleout.SampleRow{row},
			ClockSeconds: row.SecondsSinceStart,
			Index:        row.RoundIndex,
		})
	}
	r.RoundSource = "the round index stamped on every sample row, cross-checked against the write order"
	return nil
}

// groupRoundsByWriteOrder is the pre-index rule, kept for the recordings
// that have nothing else. See groupRounds for why it is necessary but not
// sufficient, and Round for the weaker rule it already replaced.
func (r *Run) groupRoundsByWriteOrder() {
	var cur []scaleout.SampleRow
	flush := func() {
		if len(cur) == 0 {
			return
		}
		clock := cur[0].SecondsSinceStart
		for _, row := range cur[1:] {
			if row.SecondsSinceStart > clock {
				clock = row.SecondsSinceStart
			}
		}
		r.Rounds = append(r.Rounds, Round{Rows: cur, ClockSeconds: clock})
		cur = nil
	}
	for _, row := range r.Samples {
		if len(cur) > 0 && row.Pod <= cur[len(cur)-1].Pod {
			flush()
		}
		cur = append(cur, row)
	}
	flush()
}

// reconstructEmptyRounds inserts the ticks that wrote no rows, recovered
// from gaps in the index sequence.
//
// A tick in which no pod was Ready still reaches the recorder's
// judgement, and judging an empty sample map deletes every warm streak. A
// replay that cannot see that tick keeps those streaks and reports a
// different run (F-9 mechanism 1). The round is inserted with no rows,
// which is all the replay needs: an empty sample map reproduces the live
// reset exactly, with no second judging path to drift from the first.
//
// Requires the stamped interval, since an empty round has no row to read a
// clock from. A recording without one gets no reconstruction, which costs
// nothing: the sensitivity view already refuses such a run rather than
// replaying it at an approximate cadence.
//
// TWO BOUNDARY EXCEPTIONS, stated because the rule above reads as absolute.
// Only gaps BETWEEN two rows-bearing rounds are filled: a recording whose
// first row carries index 3, or whose indices stop before the recorder
// did, has silent ticks at its edges that are not recovered. Both are left
// alone deliberately -- an edge gap is anchored on one side only, so its
// clock would have to be extrapolated outside the observed window rather
// than interpolated inside it. Neither changes a verdict: no streak exists
// before the first rows-bearing tick, and nothing is judged after the last
// one. The cost is that RoundCount undercounts such a run's ticks, which
// is why RoundSource reports the number of ticks it did recover rather
// than implying it found them all.
func (r *Run) reconstructEmptyRounds() {
	if r.StampedInterval <= 0 || len(r.Rounds) < 2 || r.Rounds[0].Index < 1 {
		return
	}
	filled := make([]Round, 0, len(r.Rounds))
	for i, round := range r.Rounds {
		if i > 0 {
			prev := r.Rounds[i-1]
			for idx := prev.Index + 1; idx < round.Index; idx++ {
				// Clamped below the round that follows. The stamped
				// interval is the recorder's configured cadence, not a
				// measurement of it, so when the real ticks ran closer
				// together than it claims -- the disagreement
				// resolveInterval already prints a note for -- stepping by
				// it would date a reconstructed tick PAST the real one
				// after it. Monotonicity is the only property this clock
				// carries, so it is the one that must not break.
				clock := prev.ClockSeconds + float64(idx-prev.Index)*r.StampedInterval
				if span := round.ClockSeconds - prev.ClockSeconds; span > 0 {
					limit := prev.ClockSeconds + span*float64(idx-prev.Index)/float64(round.Index-prev.Index)
					if clock > limit {
						clock = limit
					}
				}
				filled = append(filled, Round{Index: idx, ClockSeconds: clock})
				r.EmptyRounds++
			}
		}
		filled = append(filled, round)
	}
	r.Rounds = filled
	if r.EmptyRounds > 0 {
		r.RoundSource += fmt.Sprintf("; %d tick(s) in which no pod was Ready were recovered from gaps in that index and carry no rows", r.EmptyRounds)
	}
}

// resolveInterval settles the sampling cadence from two independent
// readings and says which it used.
//
// The derived reading is the median gap between consecutive rounds, which
// is what the file itself shows. The stamped reading is
// timestamp_resolution_seconds off a row the recorder stamps with its own
// configured interval -- a measured `warmed` row first, as the task
// specifies, then the other close-out rows that carry the same figure. The
// stamped one is exact where it exists (it IS the configured interval, not
// a measurement of it), so it governs, and the derived one becomes the
// cross-check whose disagreement is stated on the page.
func (r *Run) resolveInterval() {
	r.DerivedInterval = r.medianRoundGap()
	r.StampedInterval, r.StampedFromEvent = r.stampedInterval()

	switch {
	case r.StampedInterval > 0:
		r.IntervalSeconds = r.StampedInterval
		r.IntervalSource = fmt.Sprintf("timestamp_resolution_seconds on the run's %s row", r.StampedFromEvent)
	case r.DerivedInterval > 0:
		r.IntervalSeconds = r.DerivedInterval
		r.IntervalSource = "the median gap between consecutive sample ticks"
		r.IntervalNote = "No row carries the recorder's own interval, so the cadence is derived from the file and is approximate."
		return
	default:
		r.IntervalNote = "The sampling cadence could not be established: the file holds fewer than two ticks and no row carries the recorder's interval."
		return
	}

	if r.DerivedInterval <= 0 {
		r.IntervalNote = "There is only one tick in the file, so the stamped cadence could not be cross-checked against it."
		return
	}
	// Two independent readings of the same figure should agree to within
	// scheduling jitter. 2% of the stamped interval, floored at 10ms,
	// covers that without swallowing a real disagreement -- which would
	// mean the file is not what its rows say it is.
	tolerance := math.Max(0.01, 0.02*r.StampedInterval)
	if math.Abs(r.DerivedInterval-r.StampedInterval) > tolerance {
		r.IntervalNote = fmt.Sprintf("The two readings of the sampling cadence disagree: rows stamp %.4fs while consecutive ticks are %.4fs apart. Every gap below is quoted at the stamped figure; treat them with that disagreement in mind.",
			r.StampedInterval, r.DerivedInterval)
	}
}

// medianRoundGap is the middle gap between consecutive rounds, which is
// robust to the run's slowest ticks in a way a mean is not.
//
// ROWS-BEARING rounds only, and that is not an optimisation. This figure
// is the independent reading resolveInterval cross-checks the stamped
// interval against. A reconstructed empty round's clock is interpolated
// FROM the stamped interval, so including one would make the two readings
// agree by construction and quietly retire the check. It is called before
// any reconstruction happens, and filters anyway so the guarantee does
// not rest on call order alone.
func (r *Run) medianRoundGap() float64 {
	rows := make([]Round, 0, len(r.Rounds))
	for _, round := range r.Rounds {
		if len(round.Rows) > 0 {
			rows = append(rows, round)
		}
	}
	if len(rows) < 2 {
		return 0
	}
	gaps := make([]float64, 0, len(rows)-1)
	for i := 1; i < len(rows); i++ {
		if gap := rows[i].ClockSeconds - rows[i-1].ClockSeconds; gap > 0 {
			gaps = append(gaps, gap)
		}
	}
	if len(gaps) == 0 {
		return 0
	}
	sort.Float64s(gaps)
	mid := len(gaps) / 2
	if len(gaps)%2 == 1 {
		return gaps[mid]
	}
	return (gaps[mid-1] + gaps[mid]) / 2
}

// stampedInterval reads the recorder's configured interval off the rows
// that carry it. The four Kubernetes-sourced events stamp the API's own
// one-second resolution instead and are deliberately not consulted; the
// dial's declared rows stamp nothing at all.
func (r *Run) stampedInterval() (float64, string) {
	// A measured `warmed` row first, which is the row the task names and
	// the one every gap on the page is quoted against.
	ordered := []string{scaleout.EventWarmed, scaleout.EventWarmAtStart, scaleout.EventNeverWarmed, scaleout.EventPodGone}
	for _, want := range ordered {
		for _, row := range r.Events {
			if row.Event != want || row.Source == "" || row.TimestampResolutionSeconds <= 0 {
				continue
			}
			if row.Source != scaleout.SourceMeasured && row.Source != scaleout.SourceAssumedPreWindow {
				continue
			}
			return row.TimestampResolutionSeconds, want
		}
	}
	return 0, ""
}

// ResolveRunDir finds the two JSONL files the recorder wrote into dir.
// Exactly one of each must be present: two recordings in one directory are
// two runs, and guessing which pair belongs together is how a report ends
// up rendering one run's events against another's samples.
func ResolveRunDir(dir string) (eventsPath, samplesPath string, err error) {
	eventsPath, err = soleMatch(dir, "scaleout-events-*.jsonl")
	if err != nil {
		return "", "", err
	}
	samplesPath, err = soleMatch(dir, "scaleout-samples-*.jsonl")
	if err != nil {
		return "", "", err
	}
	return eventsPath, samplesPath, nil
}

func soleMatch(dir, pattern string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		return "", fmt.Errorf("search %q for %s: %w", dir, pattern, err)
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no file matching %s in %q", pattern, dir)
	case 1:
		return matches[0], nil
	default:
		sort.Strings(matches)
		return "", fmt.Errorf("%d files match %s in %q (%v): a run directory holds one recording, and this report renders one run", len(matches), pattern, dir, matches)
	}
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
