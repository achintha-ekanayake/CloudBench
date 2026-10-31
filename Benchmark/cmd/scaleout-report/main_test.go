package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudbench/internal/scaleoutreport"
)

// resolveRunDirForTest and mustSamples keep the symlink case reading the
// two files by the same naming the tool itself resolves them by.
func resolveRunDirForTest(dir string) (string, string, error) {
	return scaleoutreport.ResolveRunDir(dir)
}

func mustSamples(t *testing.T) string {
	t.Helper()
	_, samples, err := scaleoutreport.ResolveRunDir(realRunDir)
	if err != nil {
		t.Fatal(err)
	}
	return samples
}

const (
	realRunDir     = "../../calibration/runs/20261028T220226Z-go-scale-r1"
	realThresholds = "../../calibration/thresholds/go.yaml"
	realEvents     = realRunDir + "/scaleout-events-catalog-20261028T221156Z.jsonl"
	realSamples    = realRunDir + "/scaleout-samples-catalog-20261028T221156Z.jsonl"
)

// Every flag is validated before a single file is opened, the ordering
// cmd/scaleout-recorder and cmd/profile-runner both follow: a
// contradictory invocation has to be refused by the message that names the
// contradiction, not by whatever the first read happens to fail on. Each
// case below points at paths that exist, so a case that got as far as
// reading them would fail with a different message than the one asserted.
func TestRun_ValidatesFlagsBeforeReadingAnything(t *testing.T) {
	out := filepath.Join(t.TempDir(), "report.html")

	tests := []struct {
		name    string
		args    []string
		wantMsg string
	}{
		{
			name:    "no out",
			args:    []string{"--run-dir", realRunDir},
			wantMsg: "--out is required",
		},
		{
			name:    "no inputs at all",
			args:    []string{"--out", out},
			wantMsg: "--run-dir or both --events and --samples are required",
		},
		{
			name:    "both forms of input",
			args:    []string{"--run-dir", realRunDir, "--events", realEvents, "--samples", realSamples, "--out", out},
			wantMsg: "cannot be combined",
		},
		{
			name:    "samples without events",
			args:    []string{"--samples", realSamples, "--out", out},
			wantMsg: "--samples was given without --events",
		},
		{
			name:    "events without samples",
			args:    []string{"--events", realEvents, "--out", out},
			wantMsg: "--events was given without --samples",
		},
		{
			name:    "positional argument",
			args:    []string{"--run-dir", realRunDir, "--out", out, "stray"},
			wantMsg: "unexpected argument",
		},
		{
			name:    "out over an input",
			args:    []string{"--events", realEvents, "--samples", realSamples, "--out", realEvents},
			wantMsg: "is also an input to this report",
		},
		{
			name:    "out over the threshold artifact",
			args:    []string{"--run-dir", realRunDir, "--thresholds", realThresholds, "--out", realThresholds},
			wantMsg: "is also an input to this report",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := run(tc.args)
			if err == nil {
				t.Fatal("expected a refusal, got none")
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("error %q does not mention %q", err, tc.wantMsg)
			}
			if _, statErr := os.Stat(out); statErr == nil {
				t.Fatal("a refused invocation wrote an output file")
			}
		})
	}
}

// An unreadable input refuses before the output exists. A half-written
// report is worse than none, because it still opens.
func TestRun_LeavesNoPartialOutputOnARefusal(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "report.html")

	events := filepath.Join(dir, "scaleout-events-catalog-20261031T000000Z.jsonl")
	samples := filepath.Join(dir, "scaleout-samples-catalog-20261031T000000Z.jsonl")
	good := `{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"p1","event":"ready","stage":"ready-warming","source":"measured","seconds_since_start":0,"timestamp_resolution_seconds":1,"ref_p95_latency_ms":0,"ref_served_rate_per_cpu":0}`
	if err := os.WriteFile(events, []byte(good+"\n{broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(samples, []byte(`{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"p1","seconds_since_start":0,"request_count":0,"cpu_seconds":0,"served_rate":-1,"cpu_cores":-1,"served_rate_per_cpu":-1,"p95_latency_ms":-1,"stage":"ready-warming","source":"measured"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := run([]string{"--run-dir", dir, "--out", out})
	if err == nil {
		t.Fatal("expected a refusal")
	}
	if !strings.Contains(err.Error(), ":2:") {
		t.Fatalf("error %q should name the offending line", err)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatal("a refused run wrote HTML")
	}
}

// The whole tool, end to end, against the run the story names: one HTML
// file, self-contained, carrying the measured gap from that run's events
// file.
func TestRun_RendersTheRealRun(t *testing.T) {
	out := filepath.Join(t.TempDir(), "report.html")
	if err := run([]string{"--run-dir", realRunDir, "--thresholds", realThresholds, "--out", out}); err != nil {
		t.Fatalf("run: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read the report: %v", err)
	}
	page := string(raw)
	for _, want := range []string{
		"<!DOCTYPE html>",
		"catalog-6cfbdd87bf-mhgzq",
		"400.73s (±1s resolution)",
		"yes, within the ±1s the file states",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the report does not carry %q", want)
		}
	}
	for _, forbidden := range []string{"<script", "<link ", "https://", "src="} {
		if strings.Contains(page, forbidden) {
			t.Fatalf("the report references something external: %q", forbidden)
		}
	}

	// A report is a pure function of files that still exist, so rendering
	// it again over itself is allowed -- unlike a recording, which the
	// recorder refuses to overwrite because it cannot be reproduced.
	if err := run([]string{"--events", realEvents, "--samples", realSamples, "--thresholds", realThresholds, "--out", out}); err != nil {
		t.Fatalf("re-render over the same path: %v", err)
	}
}

// Without the threshold artifact the page still renders; only the
// sensitivity view is withheld, and it says what it needs.
func TestRun_RendersWithoutThresholds(t *testing.T) {
	out := filepath.Join(t.TempDir(), "report.html")
	if err := run([]string{"--run-dir", realRunDir, "--out", out}); err != nil {
		t.Fatalf("run: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	if !strings.Contains(page, "3. Per-pod timeline") {
		t.Fatal("the timeline must render without the artifact")
	}
	if !strings.Contains(page, "--thresholds") {
		t.Fatal("the sensitivity view must name the flag it needs")
	}
}

// The "never write the page over an input" guard asks the filesystem, not
// the path strings: a symlinked run directory, a hard link or a bind mount
// all give two spellings of one file, and comparing cleaned paths would
// miss every one of them.
func TestRun_RefusesToWriteOverAnInputReachedByAnotherName(t *testing.T) {
	dir := t.TempDir()

	t.Run("symlinked directory", func(t *testing.T) {
		link := filepath.Join(dir, "linked-run")
		abs, err := filepath.Abs(realRunDir)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(abs, link); err != nil {
			t.Skipf("symlinks unavailable here: %v", err)
		}
		// --out names the events file through the symlink; --events names
		// it directly. The two strings differ; the file does not.
		events, _, err := resolveRunDirForTest(realRunDir)
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(link, filepath.Base(events))
		err = run([]string{"--events", events, "--samples", mustSamples(t), "--out", out})
		if err == nil || !strings.Contains(err.Error(), "is also an input to this report") {
			t.Fatalf("expected the guard to refuse, got %v", err)
		}
	})

	t.Run("hard link", func(t *testing.T) {
		copyDir := t.TempDir()
		events := filepath.Join(copyDir, "scaleout-events-catalog-20261031T000000Z.jsonl")
		samples := filepath.Join(copyDir, "scaleout-samples-catalog-20261031T000000Z.jsonl")
		good := `{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"p1","event":"ready","stage":"ready-warming","source":"measured","seconds_since_start":0,"timestamp_resolution_seconds":1,"ref_p95_latency_ms":0,"ref_served_rate_per_cpu":0}`
		if err := os.WriteFile(events, []byte(good+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(samples, []byte(`{"ts":"2026-10-31T00:00:00Z","service":"catalog","pod":"p1","seconds_since_start":0,"request_count":0,"cpu_seconds":0,"served_rate":-1,"cpu_cores":-1,"served_rate_per_cpu":-1,"p95_latency_ms":-1,"stage":"ready-warming","source":"measured"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		hard := filepath.Join(copyDir, "another-name.jsonl")
		if err := os.Link(events, hard); err != nil {
			t.Skipf("hard links unavailable here: %v", err)
		}
		err := run([]string{"--events", events, "--samples", samples, "--out", hard})
		if err == nil || !strings.Contains(err.Error(), "is also an input to this report") {
			t.Fatalf("expected the guard to refuse a hard link to an input, got %v", err)
		}
	})
}

// The page is moved into place, so the destination only ever holds a
// complete page: a failure partway through the write must not leave the
// half-written report the contract says cannot exist.
func TestRun_WritesThePageIntoPlaceAtomically(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "report.html")

	// An existing page at the destination is replaced wholesale, never
	// truncated first and then filled.
	if err := os.WriteFile(out, []byte("<!DOCTYPE html>previous page"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--run-dir", realRunDir, "--thresholds", realThresholds, "--out", out}); err != nil {
		t.Fatalf("run: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "previous page") {
		t.Fatal("the previous page survived into the new one")
	}
	if !strings.HasSuffix(strings.TrimSpace(string(raw)), "</html>") {
		t.Fatal("the written page is not complete")
	}

	// No temporary file is left beside it, on success or on a refusal.
	if err := run([]string{"--run-dir", realRunDir, "--thresholds", filepath.Join(dir, "absent.yaml"), "--out", out}); err != nil {
		t.Fatalf("a missing threshold artifact withholds one view, it does not fail the run: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "report.html" && e.Name() != "absent.yaml" {
			t.Fatalf("stray file left in the output directory: %q", e.Name())
		}
	}

	// And the report is readable rather than 0600, like every other file
	// these tools write.
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("report mode %v, want 0644", info.Mode().Perm())
	}
}
