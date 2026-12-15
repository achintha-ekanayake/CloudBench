{{- /*
templates/_probes.tpl -- one definition of how a probe field is checked,
shared by every guard that reads one.

Two guards now read the services' `probes:` blocks, for two different
quantities: the warm-up dial's startup burn against a startup DEADLINE
(templates/_warmup.tpl, AD-26), and the latency fault's magnitude against a
per-probe TIMEOUT (templates/_fault.tpl, AD-14). They check the same six
fields for the same reasons -- a field that is absent renders EMPTY, which
Helm reports as a successful render and the API server rejects afterwards, a
long way from its cause -- so the check lives once and each caller supplies
the clause saying what it needs the field for.

They cover different services, which is why neither guard can be the other's
check: the warm-up guard runs for the three DIALLED services, and the fault
guard for the four FAULTABLE ones. `orders` is faultable and never dialled,
so before this file existed it was the one service whose probe fields no
guard read at all.
*/ -}}

{{- /*
cloudbench.probe.int checks one integer probe field -- its type, that it is
whole, and a minimum -- and returns it.

One definition rather than a copy per field: these became load-bearing chart
values the moment a guard started reading them, and a per-field copy of "is
it an int" is how one of the six ends up accepting a string.

Takes: cfgFile, field, value, min, reason.
*/ -}}
{{- define "cloudbench.probe.int" -}}
{{- $cfgFile := .cfgFile -}}
{{- $field := .field -}}
{{- $v := .value -}}
{{- $min := .min -}}
{{- $reason := .reason -}}
{{- if kindIs "invalid" $v -}}
{{- fail (printf "%s: %s is not set. A field left out renders EMPTY -- which Helm reports as a successful render and the API server rejects afterwards, a long way from its cause. %s See values.yaml's \"Probe timings\"." $cfgFile $field $reason) -}}
{{- end -}}
{{- if or (kindIs "string" $v) (kindIs "bool" $v) (kindIs "map" $v) (kindIs "slice" $v) -}}
{{- fail (printf "%s: %s = %v is a %s, not a whole number of seconds (or, for failureThreshold, of consecutive failures). Write it bare and unquoted. %s This chart refuses a shape it cannot compute a bound from rather than rendering a probe Kubernetes will reject later." $cfgFile $field $v (kindOf $v) $reason) -}}
{{- end -}}
{{- $n := float64 $v -}}
{{- if ne $n (floor $n) -}}
{{- fail (printf "%s: %s = %v is not a whole number. Kubernetes probe fields are integers." $cfgFile $field $v) -}}
{{- end -}}
{{- if lt $n (float64 $min) -}}
{{- fail (printf "%s: %s = %v is below its minimum of %v. Kubernetes rejects it, and a render-time bound is computed from it, so a value out of range here would produce a bound that means nothing. %s" $cfgFile $field $v $min $reason) -}}
{{- end -}}
{{- int64 $n -}}
{{- end -}}
