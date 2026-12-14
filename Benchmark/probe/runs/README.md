# Probe runs

One directory per run of `../run-probe.sh`, named
`<UTC timestamp>-<arm>-r<repeat>`. Each holds everything the run produced:

| | |
|---|---|
| `run.json` | the provenance a figure must be able to cite -- arm, preset and its sha256, the values overlay and its sha256, the profile and its sha256, offered rate, the live HPA's own spec, image digest, CPU request/limit, both probe specs, replica counts, restart counts, the in-run `scale()` refusal, UTC start and end, and any refusal |
| `scaleout-samples-*.jsonl` | the raw per-pod series, retained in full so a threshold change re-applies offline with no new cluster run |
| `scaleout-events-*.jsonl` | one row per pod per stage transition, including the `warmed` verdict and its authority |
| `profile-result-*.json` | `cmd/profile-runner`'s configured-vs-achieved per stage |
| `report.json` | `../analyse-probe.py`'s own output for this run, written beside the raw material rather than only to a terminal |
| `recorder.log`, `profile-runner.log`, `reset.log` | the three processes' own output |

**A refused run is kept, not deleted.** `run.json`'s `refusal` field names
why, and `analyse-probe.py` excludes the run by name with that reason. A
quietly dropped repeat is how a figure stops being reproducible -- the
mistake `../../calibration/runs/citable.txt` exists to prevent. Read the
analyser's own exclusion list rather than deciding which directories to
pool by filename.

**Which runs a figure may quote is `analyse-probe.py`'s verdict, not a
glob.** Deriving from whichever directories happen to be present silently
pooled four superseded calibration runs once and produced a mean half the
real figure. Run the analyser over the whole set and read what it admits:

    python3 -I ../analyse-probe.py <dirs...> --out matrix.json

Conditions every run shares, and the reason for each, are in `../README.md`.
