// Command scaleout-report renders one scale-out recording as a single
// self-contained HTML page (SPEC-autoscaler-readiness CAP-3: the
// measurement has to be readable "as a timeline").
//
// It is the reading end of cmd/scaleout-recorder. It takes that tool's two
// JSONL files and writes one HTML file holding the per-pod series against
// time since start, the per-pod created -> scheduled -> containers-started
// -> Ready -> warmed timeline, and the Ready-to-warmed gap as a
// sensitivity curve over the warmed thresholds. The page has no server, no
// CDN reference, no script and no image: it opens offline, which is the
// only way a run's evidence is still readable months later.
//
// Like profile-runner and the recorder this is an operator CLI, not part
// of the control-plane (AD-1) -- except that this one never touches a
// cluster at all. It reads files. A warmed verdict is only ever
// internal/warmjudge's, the one implementation AD-24 permits: the
// sensitivity view replays the recorded samples through it rather than
// applying a second rule of its own.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cloudbench/internal/scaleoutreport"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "scaleout-report: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	// flag.ContinueOnError with string flags only, the convention every
	// cmd in this module follows -- no flag.Bool/Duration/Float64 exists
	// anywhere in it.
	fs := flag.NewFlagSet("scaleout-report", flag.ContinueOnError)
	runDir := fs.String("run-dir", "", "directory holding one recording's scaleout-events-*.jsonl and scaleout-samples-*.jsonl, resolved by the recorder's own naming. Use this or --events/--samples, not both")
	eventsPath := fs.String("events", "", "path to the recording's events JSONL. Requires --samples")
	samplesPath := fs.String("samples", "", "path to the recording's samples JSONL. Requires --events")
	thresholdsPath := fs.String("thresholds", "", "path to the YAML threshold artifact the run was judged with. Optional: without it the series and timeline views still render and the sensitivity view says what it needs, since that view re-judges the recorded samples at a range of thresholds and has nothing to vary without the artifact's own figures")
	outPath := fs.String("out", "", "path to write the HTML page to (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument(s) %q", fs.Args())
	}

	// Every flag is validated before a single file is opened, the ordering
	// cmd/scaleout-recorder and cmd/profile-runner both follow: a
	// contradictory invocation must be refused by the message that names
	// the contradiction, not by whatever the first read happens to fail
	// on.
	if *outPath == "" {
		return errors.New("--out is required")
	}
	events, samples, err := resolveInputs(*runDir, *eventsPath, *samplesPath)
	if err != nil {
		return err
	}
	for _, in := range []string{events, samples, *thresholdsPath} {
		if in == "" {
			continue
		}
		same, err := samePath(in, *outPath)
		if err != nil {
			return err
		}
		if same {
			// A report is re-derivable from its inputs and is therefore
			// written over, unlike a recording. That makes writing it on
			// top of an input the one irreversible mistake available here.
			return fmt.Errorf("--out %q is also an input to this report: writing the page there would destroy the recording it is made from", *outPath)
		}
	}

	recording, err := scaleoutreport.LoadRun(events, samples)
	if err != nil {
		return err
	}
	model := scaleoutreport.Build(recording)
	sens := scaleoutreport.BuildSensitivity(recording, model, *thresholdsPath)

	// Rendered whole, in memory, before the output file exists: a refusal
	// must leave no partial HTML behind, and a half-written report is
	// worse than none because it still opens.
	var page strings.Builder
	if err := scaleoutreport.Render(&page, model, sens); err != nil {
		return err
	}

	if err := writeAtomically(*outPath, page.String()); err != nil {
		return err
	}

	fmt.Printf("report: %s\n", *outPath)
	if !sens.Available {
		fmt.Printf("note:   the sensitivity view was not produced -- %s\n", sens.Reason)
	}
	return nil
}

// resolveInputs settles which two files to read. The two forms are
// mutually exclusive rather than merged: silently preferring one over the
// other would let an operator believe they rendered a run they did not.
func resolveInputs(runDir, eventsPath, samplesPath string) (string, string, error) {
	explicit := eventsPath != "" || samplesPath != ""
	switch {
	case runDir == "" && !explicit:
		return "", "", errors.New("--run-dir or both --events and --samples are required")
	case runDir != "" && explicit:
		return "", "", errors.New("--run-dir cannot be combined with --events/--samples: pass the directory or the two files, not both")
	case runDir != "":
		return scaleoutreport.ResolveRunDir(runDir)
	case eventsPath == "":
		return "", "", errors.New("--samples was given without --events: both files are needed, the events for the timeline and the samples for the series")
	case samplesPath == "":
		return "", "", errors.New("--events was given without --samples: both files are needed, the events for the timeline and the samples for the series")
	default:
		return eventsPath, samplesPath, nil
	}
}

// samePath reports whether two paths name the same file.
//
// It asks the filesystem rather than comparing cleaned strings, because
// the strings agree far less often than the files do: a symlinked run
// directory, a hard link or a bind mount all give two spellings of one
// file, and this is the guard against writing the page over the recording
// it was made from.
//
// os.SameFile needs both paths to exist, and either may not. A fresh
// --out usually does not, and --thresholds legitimately may not either --
// a threshold artifact that cannot be read withholds the sensitivity view
// and does not fail the run, so this guard must not be the thing that
// turns that into a failure. Where a stat comes back "not found" the
// comparison falls back to absolute paths, which is exactly as strong as
// it needs to be: a file that does not exist cannot be aliased to another
// name.
func samePath(in, out string) (bool, error) {
	inInfo, inErr := os.Stat(in)
	outInfo, outErr := os.Stat(out)
	for path, err := range map[string]error{in: inErr, out: outErr} {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("stat %q: %w", path, err)
		}
	}
	if inErr == nil && outErr == nil {
		return os.SameFile(inInfo, outInfo), nil
	}
	absIn, err := filepath.Abs(in)
	if err != nil {
		return false, fmt.Errorf("resolve %q: %w", in, err)
	}
	absOut, err := filepath.Abs(out)
	if err != nil {
		return false, fmt.Errorf("resolve %q: %w", out, err)
	}
	return absIn == absOut, nil
}

// writeAtomically writes the page through a temporary file in the output's
// own directory and renames it into place.
//
// Opening the destination with O_TRUNC and writing into it would hold the
// "a refusal leaves no partial HTML" contract only for a refusal that
// happens before the write: a full disk partway through leaves exactly the
// half-written page that still opens. A rename within one directory is
// atomic, so the destination only ever holds a complete page -- the
// previous one or the new one.
//
// O_EXCL on the temporary file, and O_TRUNC is never used on the
// destination: unlike a recording, which cannot be reproduced and which
// the recorder therefore refuses to overwrite, this page is a pure
// function of files that still exist, so replacing it is correct. The
// samePath guard is what keeps that replacement away from an input.
func writeAtomically(path, content string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create a temporary file beside %q: %w", path, err)
	}
	// Removed on every failure path below, so a refused run leaves neither
	// a partial page nor a stray temporary file.
	defer os.Remove(tmp.Name())

	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return fmt.Errorf("write %q: %w", tmp.Name(), err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close %q: %w", tmp.Name(), err)
	}
	// CreateTemp makes the file 0600; a report is not a secret and should
	// read like every other file these tools write.
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return fmt.Errorf("set permissions on %q: %w", tmp.Name(), err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("move the rendered page into %q: %w", path, err)
	}
	return nil
}
