{{- /*
templates/_duration.tpl -- one definition of what a duration string means
to this chart, shared by every guard that has to compare two of them.

Why it is not in _warmup.tpl, where it started: the latency fault's bound
(templates/_fault.tpl) has to convert a delay to seconds for exactly the
same reason the warm-up dial's ramps do -- Helm has no duration parser --
and two copies of the accepted spellings is how one of them ends up
accepting a unit the other refuses. That is this chart's own stated reason
for having named templates at all; see _warmup.tpl's header.

Callers pass `reason`, one clause saying what the value is for and why it
has to be parsed, which every failure message ends with. The messages
themselves are identical for every caller, so a spelling refused in one
guard is refused in the same words in the other.
*/ -}}

{{- /*
cloudbench.duration.seconds converts a Go duration string to a float count
of seconds.

It accepts a single number and unit only (45s, 1500ms, 2m), not Go's
compound form (1m30s): every caller has to be able to ORDER or COMPARE the
result, and a compound form serves no purpose a plain one cannot -- write
90s. Go's own time.ParseDuration, which the services and cmd/fault-daemon
use, accepts the wider form, so this chart is deliberately the stricter of
the two halves.

Takes: cfgFile, field (what to name in a failure), value, reason.
*/ -}}
{{- define "cloudbench.duration.seconds" -}}
{{- $cfgFile := .cfgFile -}}
{{- $field := .field -}}
{{- $reason := .reason -}}
{{- if kindIs "invalid" .value -}}
{{- fail (printf "%s: %s is not set. %s" $cfgFile $field $reason) -}}
{{- end -}}
{{- if not (kindIs "string" .value) -}}
{{- fail (printf "%s: %s = %v is a %s, not a duration string. Write it quoted or bare as YAML text (0s, 45s, 2m); a bare number here is a number, not a duration. %s" $cfgFile $field .value (kindOf .value) $reason) -}}
{{- end -}}
{{- $raw := .value -}}
{{- if hasPrefix "-" $raw -}}
{{- fail (printf "%s: %s = %q is negative. %s" $cfgFile $field $raw $reason) -}}
{{- end -}}
{{- if not (regexMatch "^[0-9]+(\\.[0-9]+)?(ns|us|µs|ms|s|m|h)$" $raw) -}}
{{- fail (printf "%s: %s = %q is not a duration this chart can order. Write one number and one unit from ns/us (also spelled µs, which is what Go's own duration formatting prints, so both are accepted here)/ms/s/m/h (for example 0s, 1500ms, 45s, 2m) -- not a bare number and not Go's compound form like 1m30s (write 90s). %s" $cfgFile $field $raw $reason) -}}
{{- end -}}
{{- $num := float64 (regexFind "^[0-9]+(\\.[0-9]+)?" $raw) -}}
{{- /* µ is not in [a-z], so it has to be named explicitly or "5µs"
       would yield the unit "s" and be read as 5 SECONDS. */ -}}
{{- $unit := regexFind "[a-zµ]+$" $raw -}}
{{- if eq $unit "ns" -}}
{{- divf $num 1000000000.0 -}}
{{- else if or (eq $unit "us") (eq $unit "µs") -}}
{{- divf $num 1000000.0 -}}
{{- else if eq $unit "ms" -}}
{{- divf $num 1000.0 -}}
{{- else if eq $unit "s" -}}
{{- $num -}}
{{- else if eq $unit "m" -}}
{{- mulf $num 60.0 -}}
{{- else -}}
{{- mulf $num 3600.0 -}}
{{- end -}}
{{- end -}}
