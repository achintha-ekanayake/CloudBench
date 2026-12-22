package metricsmw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The canonical boundary hash is computed in two languages: here, and in
// calibration/records.py. A hash that depended on which language rendered it
// would not be a hash of the configuration, and the two implementations could
// drift apart without anything noticing -- so both are asserted against ONE
// committed value, the one records.json registers.
//
// If this fails after a boundary change, regenerate records.json
// (`python3 calibration/records.py --write`). That is the intended coupling:
// a boundary change must move the registered record, because every baseline
// binds to it.
func TestBucketBoundariesSHA256_MatchesTheRegisteredCalibrationRecord(t *testing.T) {
	path := filepath.Join("..", "..", "calibration", "records.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the registered calibration record: %v", err)
	}
	var doc struct {
		Monitoring struct {
			SHA256    string    `json:"histogram_boundaries_sha256"`
			Canonical string    `json:"histogram_boundaries_canonical"`
			Seconds   []float64 `json:"histogram_boundaries_seconds"`
		} `json:"monitoring_configuration"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	if got := BucketBoundariesSHA256(); got != doc.Monitoring.SHA256 {
		t.Fatalf("Go computes %q and calibration/records.json registers %q.\n"+
			"Either the boundaries changed without regenerating the record "+
			"(run `python3 calibration/records.py --write`), or the two "+
			"canonical forms have drifted apart.", got, doc.Monitoring.SHA256)
	}
	// Also pin the boundaries themselves, so a change that happened to
	// collide on the hash -- or a record regenerated from a different
	// source -- is still caught.
	got := BucketBoundaries()
	if len(got) != len(doc.Monitoring.Seconds) {
		t.Fatalf("Go declares %d boundaries and the record carries %d",
			len(got), len(doc.Monitoring.Seconds))
	}
	for i := range got {
		if got[i] != doc.Monitoring.Seconds[i] {
			t.Fatalf("boundary %d: Go has %v, the record has %v",
				i, got[i], doc.Monitoring.Seconds[i])
		}
	}
}

// BucketBoundaries returns a copy: a caller that mutated it would silently
// change what every later hash is taken over.
func TestBucketBoundaries_ReturnsACopy(t *testing.T) {
	before := BucketBoundariesSHA256()
	got := BucketBoundaries()
	got[0] = 999
	if after := BucketBoundariesSHA256(); after != before {
		t.Fatal("mutating the returned slice changed the hash, so it is not a copy")
	}
}

// TestBucketBoundariesSHA256_GuardsAreReachable exercises the two panic
// guards. They were unexercised: a Go/Python divergence would eventually
// break the shared-hash assertion above, but the guards themselves had never
// been seen to fire, and one of them is what stops two different
// configurations hashing the same.
func TestBucketBoundariesSHA256_GuardsAreReachable(t *testing.T) {
	for _, c := range []struct {
		name string
		in   []float64
		want string
	}{
		{"a boundary that is not a whole number of microseconds",
			[]float64{0.0000005}, "microsecond"},
		{"duplicate boundaries", []float64{0.00005, 0.00005}, "ascending"},
		{"descending boundaries", []float64{0.0001, 0.00005}, "ascending"},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatalf("%s did not panic", c.name)
				}
				if msg, ok := r.(string); ok && !strings.Contains(msg, c.want) {
					t.Errorf("panic %q does not name %q", msg, c.want)
				} else if err, ok := r.(error); ok && !strings.Contains(err.Error(), c.want) {
					t.Errorf("panic %q does not name %q", err, c.want)
				}
			}()
			canonicalBoundaries(c.in)
		})
	}
}
