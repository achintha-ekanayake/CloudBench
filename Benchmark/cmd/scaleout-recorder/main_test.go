package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every one of these must be rejected by run() itself, before it builds a
// cluster client -- a malformed artifact or an unparseable duration must
// never reach the apiserver, and must certainly never scale anything. No
// cluster is reachable from a test, so a case that got that far would fail
// with a kubeconfig error instead of the message asserted here, which is
// what makes these assertions meaningful.
func TestRun_RejectsBadInputBeforeAnyClusterCall(t *testing.T) {
	good := writeThresholds(t, `window: 10s
latencyEpsilon: 0.15
ratePerCPUEpsilon: 0.15
warmSustainedFor: 30s
warmBaseline:
  p95LatencyMs: 12.0
  p95LatencyMsValid: false
  servedRatePerCPU: 40.0
  recordedFrom: "fixture"
  recordedAtPerPodRate: 200
  validity:
    evidence:
      runs: ["fixture-r2", "fixture-r3"]
      sampleCount: 192
      selectionRuleSha256: "fixture-rule"
      steadinessState: "PASS"
    measuredUnder:
      histogramBucketsSha256: "fixture-buckets"
      cpuLimit: "250m"
      memoryLimit: "256Mi"
      perPodRate: 200
      imageDigest: "sha256:fixture"
      referenceLoadSha256: "fixture-ref"

`)

	tests := []struct {
		name    string
		args    []string
		wantMsg string
	}{
		{
			name:    "no thresholds",
			args:    []string{"--service", "catalog", "--duration", "1m"},
			wantMsg: "--thresholds is required",
		},
		{
			name:    "no service",
			args:    []string{"--thresholds", good, "--duration", "1m"},
			wantMsg: "--service is required",
		},
		{
			name:    "no duration",
			args:    []string{"--thresholds", good, "--service", "catalog"},
			wantMsg: "--duration is required",
		},
		{
			name:    "unparseable duration",
			args:    []string{"--thresholds", good, "--service", "catalog", "--duration", "five minutes"},
			wantMsg: "--duration \"five minutes\" is not a valid duration",
		},
		{
			name:    "zero duration",
			args:    []string{"--thresholds", good, "--service", "catalog", "--duration", "0s"},
			wantMsg: "must be > 0",
		},
		{
			name:    "absent artifact",
			args:    []string{"--thresholds", filepath.Join(t.TempDir(), "nope.yaml"), "--service", "catalog", "--duration", "1m"},
			wantMsg: "read thresholds",
		},
		{
			name:    "artifact with an unknown key",
			args:    []string{"--thresholds", writeThresholds(t, "window: 10s\nlatencyEpsilson: 0.2\n"), "--service", "catalog", "--duration", "1m"},
			wantMsg: "parse thresholds",
		},
		{
			name:    "artifact missing the baseline",
			args:    []string{"--thresholds", writeThresholds(t, "window: 10s\nlatencyEpsilon: 0.2\nratePerCPUEpsilon: 0.2\n"), "--service", "catalog", "--duration", "1m"},
			wantMsg: "warmBaseline is required",
		},
		{
			// A verdict would never read a full window, so the thresholds
			// could not mean what they say.
			name:    "interval longer than the window",
			args:    []string{"--thresholds", good, "--service", "catalog", "--duration", "1m", "--interval", "30s"},
			wantMsg: "longer than the thresholds' window",
		},
		{
			name:    "non-integer scale target",
			args:    []string{"--thresholds", good, "--service", "catalog", "--duration", "1m", "--scale-to", "three"},
			wantMsg: "--scale-to \"three\" is not an integer",
		},
		{
			name:    "trailing positional argument",
			args:    []string{"--thresholds", good, "--service", "catalog", "--duration", "1m", "catalog"},
			wantMsg: "unexpected argument(s)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := run(tc.args)
			if err == nil {
				t.Fatalf("run() = nil, want an error containing %q", tc.wantMsg)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("run() = %q, want it to contain %q", err, tc.wantMsg)
			}
		})
	}
}

// A run's measurements cannot be reproduced, so an existing output file is
// never silently overwritten.
func TestCreateOutput_RefusesToOverwriteAnExistingRun(t *testing.T) {
	dir := t.TempDir()
	if _, err := createOutput(dir, "run.jsonl"); err != nil {
		t.Fatalf("first createOutput() = %v", err)
	}
	if _, err := createOutput(dir, "run.jsonl"); err == nil {
		t.Fatal("second createOutput() = nil, want a refusal rather than a truncated previous run")
	}
}

func TestSplitConditions(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"image-cached", 1},
		{"image-cached,node-idle", 2},
		{"image-cached, node-idle ", 2},
		{"image-cached,,node-idle,", 2},
	}
	for _, tc := range tests {
		if got := splitConditions(tc.in); len(got) != tc.want {
			t.Fatalf("splitConditions(%q) = %v, want %d entries", tc.in, got, tc.want)
		}
	}
}

func writeThresholds(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "thresholds.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

// The evidence verification has to be REACHED by the recorder, not merely to
// exist in warmjudge. Both directions are asserted: a baseline claiming to be
// a measurement is refused when the registered calibration record it must be
// checked against is not there, and the identical file declaring itself
// invalid passes straight through, because an invalid baseline makes no claim
// to verify.
func TestRun_VerifiesAClaimedMeasurementAgainstTheCalibrationRecord(t *testing.T) {
	body := func(valid string) string {
		return `window: 10s
latencyEpsilon: 0.15
ratePerCPUEpsilon: 0.15
warmSustainedFor: 30s
warmBaseline:
  p95LatencyMs: 12.0
  p95LatencyMsValid: ` + valid + `
  servedRatePerCPU: 40.0
  recordedFrom: "fixture"
  recordedAtPerPodRate: 200
  validity:
    evidence:
      runs: ["r2", "r3"]
      sampleCount: 192
      selectionRuleSha256: "rule"
      steadinessState: "PASS"
    measuredUnder:
      histogramBucketsSha256: "buckets"
      cpuLimit: "250m"
      memoryLimit: "256Mi"
      perPodRate: 200
      imageDigest: "sha256:fixture"
      referenceLoadSha256: "ref"
`
	}

	// Claiming validity, with no records.json anywhere near it.
	err := run([]string{
		"--kubeconfig", filepath.Join(t.TempDir(), "absent"),
		"--service", "catalog",
		"--thresholds", writeThresholds(t, body("true")),
		"--interval", "1s", "--duration", "1s",
		"--output-dir", filepath.Join(t.TempDir(), "out"),
	})
	if err == nil {
		t.Fatal("a baseline claiming to be a measurement was accepted with no calibration record to verify it against")
	}
	if !strings.Contains(err.Error(), "A claim nothing was compared to is refused") {
		t.Fatalf("run() = %v, want the unverifiable-claim refusal", err)
	}

	// The same file, declaring itself invalid: the verification is skipped,
	// so the run proceeds far enough to fail on the absent kubeconfig
	// instead. Without this half, the case above would also pass if the
	// recorder refused every threshold file it saw.
	err = run([]string{
		"--kubeconfig", filepath.Join(t.TempDir(), "absent"),
		"--service", "catalog",
		"--thresholds", writeThresholds(t, body("false")),
		"--interval", "1s", "--duration", "1s",
		"--output-dir", filepath.Join(t.TempDir(), "out"),
	})
	if err != nil && strings.Contains(err.Error(), "A claim nothing was compared to is refused") {
		t.Fatalf("an invalid baseline was verified anyway: %v", err)
	}
}

// TestVerifyBaselineEvidence_ReadsTheRealRegisteredRecord drives the decode
// against the committed calibration/records.json.
//
// Every other case here points --thresholds at a temp dir, so records.json is
// always absent and the function dies one statement before the decode. A
// shape change in the registered artifact would therefore turn every valid
// baseline into a blanket refusal naming the wrong cause, with the Go gate
// green. This case reaches the decode and asserts the three fields a baseline
// is verified against actually resolve.
func TestVerifyBaselineEvidence_ReadsTheRealRegisteredRecord(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "calibration", "records.json"))
	if err != nil {
		t.Fatalf("the registered calibration record is unreadable: %v", err)
	}
	var rec struct {
		Registration struct {
			ContentSHA256 string `json:"content_sha256"`
		} `json:"registration"`
		ReferenceLoad struct {
			PerPodRate   float64 `json:"value_per_pod_requests_per_second"`
			ConditionSet struct {
				CPULimit    string `json:"cpu_limit"`
				MemoryLimit string `json:"memory_limit"`
			} `json:"condition_set"`
		} `json:"reference_load"`
		Selection struct {
			Rule struct {
				Fraction float64 `json:"fraction"`
			} `json:"rule"`
			Gate struct {
				Band struct {
					Resolved bool `json:"resolved"`
					// Decoded here because main.go reads this key into
					// EvidenceContext.BandsPerRuntime and nothing else
					// grades the tag against the real record. While the
					// band is provisional the map is empty, so a misspelt
					// tag decodes identically -- the divergence only
					// appears once a band resolves, and then presents as
					// every runtime's baseline refused for "carries no
					// value", which is the misleading blanket refusal this
					// test exists to prevent.
					PerRun map[string]float64 `json:"fitted_values_per_runtime"`
				} `json:"band"`
			} `json:"gate"`
		} `json:"steady_state_selection"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("records.json does not decode: %v", err)
	}
	if rec.Registration.ContentSHA256 == "" {
		t.Error("registration.content_sha256 does not resolve")
	}
	if rec.ReferenceLoad.PerPodRate != 200 {
		t.Errorf("the ratified reference load decoded as %v, want 200", rec.ReferenceLoad.PerPodRate)
	}
	if rec.ReferenceLoad.ConditionSet.CPULimit == "" || rec.ReferenceLoad.ConditionSet.MemoryLimit == "" {
		t.Error("the ratified condition set does not resolve")
	}
	if rec.Selection.Rule.Fraction != 0.4 {
		t.Errorf("the selection fraction decoded as %v, want 0.4", rec.Selection.Rule.Fraction)
	}
	// The committed band is provisional, and while it is, no baseline is
	// valid and CAP-4's episode reset stays refused for every runtime. When
	// Story 10.4 resolves it this assertion is the one that must be revisited
	// deliberately rather than discovered.
	if rec.Selection.Gate.Band.Resolved {
		t.Error("the committed steadiness band is resolved; every published " +
			"consequence of it being provisional needs re-reading")
	}
	// Present, not merely false: a nil map means the reader found no such
	// key, which is a Python/Go contract break rather than a provisional
	// band. Empty is correct today.
	if rec.Selection.Gate.Band.PerRun == nil {
		t.Error("records.json carries no fitted_values_per_runtime under " +
			"steady_state_selection.gate.band; the Go reader decodes it " +
			"into BandsPerRuntime and would refuse every runtime once a " +
			"band resolves")
	}
}
