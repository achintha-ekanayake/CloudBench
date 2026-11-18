{{- /*
Render-time guards for templates/hpa.yaml's numeric fields.

Shape only. Each field's RANGE is checked at its use site in hpa.yaml,
because every one of them is out of range for a different reason and the
reason is the useful half of the message.

Why a helper at all: Helm's values arrive as float64 when they come from
values.yaml and as int64 when they come from `--set`, so a check written
against either one alone passes in one invocation path and fails in the
other. _warmup.tpl's `probeInt` already settled the idiom for this chart --
reject the kinds that cannot be a number, then coerce to float64 and compare
against its own floor -- and this is that idiom, reused rather than
re-derived. See the epic-4 retrospective on guards that differ between two
copies of the same rule.
*/ -}}
{{- define "cloudbench.hpa.wholeNumber" -}}
{{- $cfgFile := .cfgFile -}}
{{- $field := .field -}}
{{- $v := .value -}}
{{- $why := .why -}}
{{- if kindIs "invalid" $v -}}
{{- fail (printf "%s: %s is not set. %s Nothing in this chart invents a figure a run is read against -- the same rule the warm-up dial follows, for the same reason: a default nobody chose is a default nobody records." $cfgFile $field $why) -}}
{{- end -}}
{{- if or (kindIs "string" $v) (kindIs "bool" $v) (kindIs "map" $v) (kindIs "slice" $v) -}}
{{- fail (printf "%s: %s = %v is a %s, not a whole number. Write it bare and unquoted. %s" $cfgFile $field $v (kindOf $v) $why) -}}
{{- end -}}
{{- $n := float64 $v -}}
{{- if ne $n (floor $n) -}}
{{- fail (printf "%s: %s = %v is not a whole number. Replica counts and utilisation percentages are integers in the Kubernetes API." $cfgFile $field $v) -}}
{{- end -}}
{{- end -}}
