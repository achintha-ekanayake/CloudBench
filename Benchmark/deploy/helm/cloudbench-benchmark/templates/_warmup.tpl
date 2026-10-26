{{- /*
templates/_warmup.tpl -- every render-time guard on the warm-up dial
(SPEC-autoscaler-readiness CAP-2, AD-24/AD-25), and this chart's first
named template.

Why one file rather than a copy per service: the rules are identical for
frontend, catalog and checkout, and three near-identical copies of a
validation block is exactly how two of them end up a story behind the
third. AD-25 requires the no-op-cost check specifically to be enforced at
render time AND again at load time, so the counterpart to this file is
internal/warmup's strict loader and Validate; chart_test.go unmarshals
the ConfigMap this chart renders into warmup.Config and runs that
Validate, which is the one assertion that stops the two halves drifting
apart. Where they cannot be identical, this file is the stricter one and
says so at the rule concerned.

Why a render-time failure rather than a corrected value: every wrong
value here is silent. A table that never reaches capacity 1 leaves a pod
permanently below capacity and never declaring warm; a cost-free table
leaves served-rate-per-CPU rising, so a cold pod reads as warm to the
measurement that decides it; a request axis without a time axis holds a
pod below capacity forever as soon as traffic stops. None of those fails
anything, and all of them are only visible once a pod has already rolled
and a measurement run has already been spent.

Why every message names this file: Helm attributes a `fail` to whichever
template was rendering when it fired, which for these guards is usually
whichever Deployment included warmup-configmap.yaml for its checksum
annotation -- a file with no guard in it. The precedent is
templates/prometheus-config.yaml, which holds its own $cfgFile variable
for the same reason.

What this file does NOT bound, stated so it is not mistaken for complete:
**the per-request CPU cost has no render-time ceiling.** `capacity` is
bounded to (0, 1], and a capacity of 1e-6 is accepted, which asks for
roughly a millionfold multiple of a request's warm duration. AD-26's
render-time MUST is scoped to the startup burn -- a one-off cost paid
before serving begins, against a probe deadline the same chart renders --
and it has no equivalent figure to compare a per-request cost against,
because what a per-request cost costs depends on the offered rate, which
the chart cannot see. The startup burn, AD-26's probe-budget guard and
the per-request ceiling are all owned by the deferred startup-burn story
(see _bmad-output/implementation-artifacts/deferred-work.md); until then
the only protection on a per-request cost is that the burn and the wait
both stop when the client's context is cancelled.
*/ -}}

{{- /*
cloudbench.warmup.services is the list of services that can carry a dial,
and the single definition of it. frontend, catalog and checkout route
inbound HTTP domain traffic; `orders` deliberately does not (SPEC.md
CAP-2 -- it exposes only /healthz, /readyz and /metrics and never calls
metricsmw.New), so a dial on it would never run.
*/ -}}
{{- define "cloudbench.warmup.services" -}}
frontend catalog checkout
{{- end -}}

{{- /*
cloudbench.warmup.serviceConfig renders one service's dial as the YAML
document that goes into the ConfigMap. Both warmup-configmap.yaml (as the
data value) and each Deployment (as the input to its own
checksum/warmup-config) go through this one definition, so the hash a pod
rolls on cannot drift from the content it is handed.

Takes: Values, service.
*/ -}}
{{- define "cloudbench.warmup.serviceConfig" -}}
{{ toYaml (index .Values .service).warmup }}
{{- end -}}

{{- /*
cloudbench.warmup.seconds converts a Go duration string to a float count
of seconds, so this file can compare two points on a time axis -- Helm
has no duration parser, the same gap that made prometheus's scrape
interval a bare integer.

It accepts a single number and unit only (45s, 1500ms, 2m), not Go's
compound form (1m30s), because it has to be able to order the points and
a compound form has no purpose a plain one cannot serve: write 90s. The
service's own time.ParseDuration accepts the wider form, so this chart is
deliberately the stricter of the two halves; a hand-written ConfigMap
that uses the compound form still loads, and still has to pass the same
value rules there.

Takes: cfgFile, field (what to name in a failure), value.
*/ -}}
{{- define "cloudbench.warmup.seconds" -}}
{{- $cfgFile := .cfgFile -}}
{{- $field := .field -}}
{{- if not (kindIs "string" .value) -}}
{{- fail (printf "%s: %s = %v is a %s, not a duration string. Write it quoted or bare as YAML text (0s, 45s, 2m); a bare number here is a number, and internal/warmup's loader unmarshals this field into a string, so a number would fail at pod startup instead of at render time." $cfgFile $field .value (kindOf .value)) -}}
{{- end -}}
{{- $raw := .value -}}
{{- if hasPrefix "-" $raw -}}
{{- fail (printf "%s: %s = %q is negative. A point's position on the time axis and a startup delay are both measured forward from the pod's own start, so a negative value has no meaning here -- there is no time before the dial began." $cfgFile $field $raw) -}}
{{- end -}}
{{- if not (regexMatch "^[0-9]+(\\.[0-9]+)?(ns|us|ms|s|m|h)$" $raw) -}}
{{- fail (printf "%s: %s = %q is not a duration this chart can order. Write one number and one unit from ns/us/ms/s/m/h (for example 0s, 1500ms, 45s, 2m) -- not a bare number and not Go's compound form like 1m30s (write 90s). This file has to convert each point to seconds to check that a ramp's points are in increasing order, and Helm has no duration parser of its own." $cfgFile $field $raw) -}}
{{- end -}}
{{- $num := float64 (regexFind "^[0-9]+(\\.[0-9]+)?" $raw) -}}
{{- $unit := regexFind "[a-z]+$" $raw -}}
{{- if eq $unit "ns" -}}
{{- divf $num 1000000000.0 -}}
{{- else if eq $unit "us" -}}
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

{{- /*
cloudbench.warmup.validateAxis checks one table: the type, shape and
bounds of every point, that the points are ordered, and that the table
converges.

Takes: cfgFile, field (e.g. "catalog.warmup.cpu.rampByTime"), points,
isTime (true for a duration axis, false for a request-count axis).
*/ -}}
{{- define "cloudbench.warmup.validateAxis" -}}
{{- $cfgFile := .cfgFile -}}
{{- $field := .field -}}
{{- $points := .points -}}
{{- $isTime := .isTime -}}
{{- if not (kindIs "slice" $points) -}}
{{- fail (printf "%s: %s is a %s, not a list of points. Write it as a YAML list of mappings, each {at, capacity}." $cfgFile $field (kindOf $points)) -}}
{{- end -}}
{{- if lt (len $points) 2 -}}
{{- fail (printf "%s: %s has %d point(s), but a ramp needs at least 2. One point is a constant, not a ramp -- there is nothing for the service to interpolate between, and nothing that would ever reach capacity 1." $cfgFile $field (len $points)) -}}
{{- end -}}
{{- $prevAt := -1.0 -}}
{{- $prevCap := -1.0 -}}
{{- $lastCap := 0.0 -}}
{{- range $i, $p := $points -}}
{{- if not (kindIs "map" $p) -}}
{{- fail (printf "%s: %s[%d] is %v, not a point. Each entry is a mapping of exactly `at` and `capacity`, for example {at: 45s, capacity: 1.0}." $cfgFile $field $i $p) -}}
{{- end -}}
{{- range $k, $v := $p -}}
{{- if not (has $k (list "at" "capacity")) -}}
{{- fail (printf "%s: %s[%d] has an unknown key %q. A point carries exactly `at` and `capacity`; a misspelled key would otherwise be ignored here and leave the pod running a different curve than the one written. internal/warmup's loader is strict for the same reason." $cfgFile $field $i $k) -}}
{{- end -}}
{{- end -}}
{{- if not (hasKey $p "at") -}}
{{- fail (printf "%s: %s[%d] has no `at`: every point needs its position on the axis." $cfgFile $field $i) -}}
{{- end -}}
{{- if not (hasKey $p "capacity") -}}
{{- fail (printf "%s: %s[%d] has no `capacity`: every point needs the capacity fraction it holds." $cfgFile $field $i) -}}
{{- end -}}
{{- $at := 0.0 -}}
{{- if $isTime -}}
{{- $at = float64 (trim (include "cloudbench.warmup.seconds" (dict "cfgFile" $cfgFile "field" (printf "%s[%d].at" $field $i) "value" $p.at))) -}}
{{- else -}}
{{- if kindIs "string" $p.at -}}
{{- fail (printf "%s: %s[%d].at = %q is quoted. The request axis counts requests handled, so this is a bare integer, not text -- internal/warmup's loader unmarshals it into an int64, so a quoted value would fail at pod startup instead of at render time." $cfgFile $field $i $p.at) -}}
{{- end -}}
{{- if not (regexMatch "^[0-9]+$" (toString $p.at)) -}}
{{- fail (printf "%s: %s[%d].at = %v must be a whole, non-negative count of requests handled (a bare integer, not a duration and not a fraction) -- this is the request axis, not the time axis." $cfgFile $field $i $p.at) -}}
{{- end -}}
{{- $at = float64 (toString $p.at) -}}
{{- end -}}
{{- if not (or (kindIs "float64" $p.capacity) (kindIs "int" $p.capacity) (kindIs "int64" $p.capacity)) -}}
{{- fail (printf "%s: %s[%d].capacity = %v is a %s, not a number. Write it bare (0.25, 1.0) and never quoted -- internal/warmup's loader unmarshals it into a float64, so a quoted value would fail at pod startup instead of at render time." $cfgFile $field $i $p.capacity (kindOf $p.capacity)) -}}
{{- end -}}
{{- $cap := float64 $p.capacity -}}
{{- if or (le $cap 0.0) (gt $cap 1.0) -}}
{{- fail (printf "%s: %s[%d].capacity = %v must be in (0, 1]. It is a fraction of this pod's own normal serving capacity: 0 would mean a pod that never serves at all, and anything above 1 would mean a cold pod faster than a warm one." $cfgFile $field $i $p.capacity) -}}
{{- end -}}
{{- if gt $i 0 -}}
{{- if le $at $prevAt -}}
{{- fail (printf "%s: %s[%d].at = %v is not past %s[%d].at = %v. The points must be in strictly increasing order along the axis, because the service interpolates between them in the order they are written -- a table out of order describes a curve nobody intended." $cfgFile $field $i $p.at $field (sub $i 1) $prevAt) -}}
{{- end -}}
{{- if lt $cap $prevCap -}}
{{- fail (printf "%s: %s[%d].capacity = %v is below %s[%d].capacity = %v. A warm-up ramp only ever gains capacity, so a point below its predecessor is a table written out of order." $cfgFile $field $i $p.capacity $field (sub $i 1) $prevCap) -}}
{{- end -}}
{{- end -}}
{{- $prevAt = $at -}}
{{- $prevCap = $cap -}}
{{- $lastCap = $cap -}}
{{- end -}}
{{- if ne $lastCap 1.0 -}}
{{- fail (printf "%s: %s's last point has capacity %v, not 1. Every ramp must converge to warm, which makes the last point the one place a table is not free: a ramp that ends below 1 leaves the pod permanently below capacity and never declaring warm, which is a configuration mistake rather than a slow warm-up. Write the last point as `capacity: 1.0`." $cfgFile $field $lastCap) -}}
{{- end -}}
{{- end -}}

{{- /*
cloudbench.warmup.validateRamp checks one cost knob: its type, its keys,
each of its axes, the rule that a request axis cannot stand alone, and
the rule that a configured ramp must impose real cost.

Takes: cfgFile, field (e.g. "catalog.warmup.cpu"), ramp.
*/ -}}
{{- define "cloudbench.warmup.validateRamp" -}}
{{- $cfgFile := .cfgFile -}}
{{- $field := .field -}}
{{- $ramp := .ramp -}}
{{- if not (kindIs "map" $ramp) -}}
{{- fail (printf "%s: %s is a %s, not a ramp. A knob is a mapping carrying `rampByTime` and/or `rampByRequests`, each a list of {at, capacity} points -- it is never a single number: the dial interpolates a table and never evaluates a formula (AD-25)." $cfgFile $field (kindOf $ramp)) -}}
{{- end -}}
{{- range $k, $v := $ramp -}}
{{- if not (has $k (list "rampByTime" "rampByRequests")) -}}
{{- fail (printf "%s: %s has an unknown key %q. A ramp carries `rampByTime` and/or `rampByRequests` and nothing else." $cfgFile $field $k) -}}
{{- end -}}
{{- end -}}
{{- $byTime := $ramp.rampByTime | default list -}}
{{- $byRequests := $ramp.rampByRequests | default list -}}
{{- if and (not $byTime) $byRequests -}}
{{- fail (printf "%s: %s.rampByRequests is set without %s.rampByTime, which is mandatory whenever the request axis is used. The request axis advances only while traffic arrives, so on its own it cannot guarantee that a pod ever converges to warm: a pod that stops receiving requests would hold its factor below 1 indefinitely. Convergence is guaranteed by the time axis alone, and the request axis may only lower the factor below what the time axis has already reached." $cfgFile $field $field) -}}
{{- end -}}
{{- if $byTime -}}
{{- include "cloudbench.warmup.validateAxis" (dict "cfgFile" $cfgFile "field" (printf "%s.rampByTime" $field) "points" $byTime "isTime" true) -}}
{{- end -}}
{{- if $byRequests -}}
{{- include "cloudbench.warmup.validateAxis" (dict "cfgFile" $cfgFile "field" (printf "%s.rampByRequests" $field) "points" $byRequests "isTime" false) -}}
{{- end -}}

{{- /* A configured ramp has to impose real cost. A table of all 1s is
       legal, converges, and does nothing. On the mandatory cpu knob it
       satisfies the letter of "CPU is the primary knob" while leaving
       served-rate-per-CPU rising (AD-25). On either knob it is also a
       ramp that still gates the declared `warm`, so the pod would
       announce warm when a do-nothing table reaches its last point
       rather than when the ramp actually imposing cost converges. One
       axis supplying the cost is enough, since where both are configured
       the factor is their minimum. */ -}}
{{- $below := false -}}
{{- range $axis := list $byTime $byRequests -}}
{{- range $p := $axis -}}
{{- if lt (float64 $p.capacity) 1.0 -}}
{{- $below = true -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- if not $below -}}
{{- fail (printf "%s: every point in %s has capacity 1, so this ramp imposes no cost at all. A cost-free ramp is a legal no-op that passes every other rule here and still delays the declared `warm` until its own last point; on the cpu knob it also leaves served-rate-per-CPU rising, so a cold pod reads as warm to the judgement that decides it (AD-25). Give the ramp at least one point below 1, or remove it." $cfgFile $field) -}}
{{- end -}}
{{- end -}}

{{- /*
cloudbench.warmup.validate is the whole per-service check, called once
per enabled service from templates/warmup-configmap.yaml.

Takes: service, warmup (that service's .Values.<service>.warmup).
*/ -}}
{{- define "cloudbench.warmup.validate" -}}
{{- $cfgFile := "templates/_warmup.tpl" -}}
{{- $svc := .service -}}
{{- $w := .warmup -}}
{{- $base := printf "%s.warmup" $svc -}}

{{- if not (kindIs "map" $w) -}}
{{- fail (printf "%s: %s is a %s, not a dial. It is a mapping carrying `enabled`, `startupDelay`, `cpu` and `requestTime`." $cfgFile $base (kindOf $w)) -}}
{{- end -}}

{{- /* Unknown keys fail here as well as in the loader: a typo in a chart
       value is otherwise ignored silently, which is how a pod ends up
       running a curve nobody wrote. */ -}}
{{- range $k, $v := $w -}}
{{- if not (has $k (list "enabled" "startupDelay" "cpu" "requestTime")) -}}
{{- fail (printf "%s: %s has an unknown key %q. The dial carries exactly `enabled`, `startupDelay`, `cpu` and `requestTime`." $cfgFile $base $k) -}}
{{- end -}}
{{- end -}}

{{- /* enabled must be a real boolean. `--set-string <svc>.warmup.enabled=false`
       yields the STRING "false", which Helm reads as truthy, so without
       this guard that one flag turns the dial on while its author is
       plainly asking for it off. */ -}}
{{- if not (kindIs "bool" $w.enabled) -}}
{{- fail (printf "%s: %s.enabled = %v is a %s, not a boolean. Note that `--set-string %s.enabled=false` produces the string \"false\", which is truthy -- it turns the dial ON. Use `--set %s.enabled=false`, or edit values.yaml." $cfgFile $base $w.enabled (kindOf $w.enabled) $base $base) -}}
{{- end -}}

{{- /* startupDelay: type and shape only. It holds every ramp at its
       first point before the ramps' clock starts, and 0s is its off
       position. */ -}}
{{- if hasKey $w "startupDelay" -}}
{{- if $w.startupDelay -}}
{{- /* Assigned away rather than emitted: the template returns the
       converted seconds, and only its `fail` is wanted here. */ -}}
{{- $_ := include "cloudbench.warmup.seconds" (dict "cfgFile" $cfgFile "field" (printf "%s.startupDelay" $base) "value" $w.startupDelay) -}}
{{- end -}}
{{- end -}}

{{- /* cpu is mandatory and primary (AD-25). Checked before requestTime so
       "request-time knob alone" fails on the missing primary knob rather
       than on something subtler further down. */ -}}
{{- if and (hasKey $w "cpu") (not (kindIs "map" $w.cpu)) -}}
{{- fail (printf "%s: %s.cpu is a %s, not a ramp. See the knob's own message for the shape it takes." $cfgFile $base (kindOf $w.cpu)) -}}
{{- end -}}
{{- $cpu := $w.cpu | default dict -}}
{{- $cpuTime := $cpu.rampByTime | default list -}}
{{- $cpuRequests := $cpu.rampByRequests | default list -}}
{{- if and (not $cpuTime) (not $cpuRequests) -}}
{{- fail (printf "%s: %s.enabled is true but %s.cpu carries no points. The per-request CPU cost is the dial's mandatory primary knob: it is the only mechanism that lowers served rate and raises CPU use at the same time, so served-rate-per-CPU falls -- which is what the measured warmed judgement (AD-24) and DRAKE AD-9 actually read. A request-time ramp on its own raises served-rate-per-CPU and would make a cold pod read as warm, which is the whole failure this rule exists to prevent. Either give %s.cpu a ramp, or set %s.enabled to false." $cfgFile $base $base $base $base) -}}
{{- end -}}
{{- include "cloudbench.warmup.validateRamp" (dict "cfgFile" $cfgFile "field" (printf "%s.cpu" $base) "ramp" $cpu) -}}

{{- /* requestTime is optional, with its own independent ramp, and once
       configured it obeys exactly the same rules -- including having to
       impose real cost. */ -}}
{{- if and (hasKey $w "requestTime") (not (kindIs "map" $w.requestTime)) -}}
{{- fail (printf "%s: %s.requestTime is a %s, not a ramp. See the knob's own message for the shape it takes." $cfgFile $base (kindOf $w.requestTime)) -}}
{{- end -}}
{{- $rt := $w.requestTime | default dict -}}
{{- if or ($rt.rampByTime | default list) ($rt.rampByRequests | default list) -}}
{{- include "cloudbench.warmup.validateRamp" (dict "cfgFile" $cfgFile "field" (printf "%s.requestTime" $base) "ramp" $rt) -}}
{{- end -}}
{{- end -}}
