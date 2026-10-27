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

What this file DOES bound, as of the startup-burn story: `startupBurn`,
AD-26's one render-time MUST. The burn's figure is CPU-seconds and it
blocks before the pod serves anything, so its wall-clock cost is the
figure divided by the container's rendered CPU limit, and that cost is
compared against the TIGHTER of this service's own two probe budgets --
each computed from the probe fields this same chart renders, never from a
figure typed in here. See cloudbench.warmup.probeBudget for the
arithmetic and values.yaml's "Probe timings" for why the probe fields are
values at all.

What this file does NOT bound, stated so it is not mistaken for complete:
**the per-request CPU cost has no render-time ceiling.** `capacity` is
bounded to (0, 1], and a capacity of 1e-6 is accepted, which asks for
roughly a millionfold multiple of a request's warm duration. AD-26's
render-time MUST is scoped to the startup burn -- a one-off cost paid
before serving begins, against a probe deadline the same chart renders --
and it has no equivalent figure to compare a per-request cost against,
because what a per-request cost costs depends on the offered rate, which
the chart cannot see. That ceiling is **not** the startup-burn story's:
it was split off at that story's token gate and is recorded as its own
open item, with a preferred fix, in
_bmad-output/implementation-artifacts/deferred-work.md. Until it is
picked up, the only protection on a per-request cost is that the burn and
the wait both stop when the client's context is cancelled.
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
{{- fail (printf "%s: %s = %q is negative. A point's position on the time axis, a startup delay and a startup burn are all measured forward from the pod's own start -- the burn as an amount of CPU time to spend, the other two as positions on a clock -- so a negative value has no meaning for any of them: there is no time before the dial began, and no negative quantity of CPU to burn." $cfgFile $field $raw) -}}
{{- end -}}
{{- if not (regexMatch "^[0-9]+(\\.[0-9]+)?(ns|us|\u00b5s|ms|s|m|h)$" $raw) -}}
{{- fail (printf "%s: %s = %q is not a duration this chart can order. Write one number and one unit from ns/us (also spelled \u00b5s, which is what Go's own duration formatting prints, so both are accepted here)/ms/s/m/h (for example 0s, 1500ms, 45s, 2m) -- not a bare number and not Go's compound form like 1m30s (write 90s). This file has to convert each point to seconds to check that a ramp's points are in increasing order, and Helm has no duration parser of its own." $cfgFile $field $raw) -}}
{{- end -}}
{{- $num := float64 (regexFind "^[0-9]+(\\.[0-9]+)?" $raw) -}}
{{- /* \u00b5 is not in [a-z], so it has to be named explicitly or "5\u00b5s"
       would yield the unit "s" and be read as 5 SECONDS. */ -}}
{{- $unit := regexFind "[a-z\u00b5]+$" $raw -}}
{{- if eq $unit "ns" -}}
{{- divf $num 1000000000.0 -}}
{{- else if or (eq $unit "us") (eq $unit "\u00b5s") -}}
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
cloudbench.warmup.cpuCores converts a Kubernetes CPU quantity to a float
count of cores, which is the divisor AD-26's burn bound needs: the burn's
figure is CPU-seconds and the probe deadline it is measured against is
wall clock, so the rendered CPU limit is what relates them.

It accepts a bare number (1, 0.5) or the milli form (250m) only -- the
two spellings this chart actually uses. An absent or zero limit is
REFUSED rather than defaulted: with no limit there is no conversion, and
inventing one would hide an unbounded burn behind a guard that looks like
it ran.

Takes: cfgFile, field, value.
*/ -}}
{{- define "cloudbench.warmup.cpuCores" -}}
{{- $cfgFile := .cfgFile -}}
{{- $field := .field -}}
{{- $v := .value -}}
{{- if or (kindIs "invalid" $v) (kindIs "map" $v) (kindIs "slice" $v) (kindIs "bool" $v) (eq (toString $v) "") -}}
{{- fail (printf "%s: %s is not set, so the startup CPU burn cannot be converted to the wall clock a probe deadline is measured in. The burn's figure is CPU-seconds and the container's CPU limit is what turns it into wall clock (AD-26), so a burn without a limit to divide by is an unbounded burn. Set %s, or set the burn to 0s." $cfgFile $field $field) -}}
{{- end -}}
{{- $raw := toString $v -}}
{{- if not (regexMatch "^[0-9]+(\\.[0-9]+)?m?$" $raw) -}}
{{- fail (printf "%s: %s = %q is not a CPU quantity this chart can convert to cores. Write a bare number (1, 0.5) or the milli form (250m); those are the only two spellings this chart uses, and it has to divide the startup CPU burn by this figure to compare it against a probe deadline (AD-26)." $cfgFile $field $raw) -}}
{{- end -}}
{{- $cores := 0.0 -}}
{{- if hasSuffix "m" $raw -}}
{{- $cores = divf (float64 (trimSuffix "m" $raw)) 1000.0 -}}
{{- else -}}
{{- $cores = float64 $raw -}}
{{- end -}}
{{- if le $cores 0.0 -}}
{{- fail (printf "%s: %s = %q is zero. The startup CPU burn's wall-clock cost is the configured CPU-seconds divided by this figure, so a zero limit makes that cost infinite (AD-26). Give the container a real CPU limit, or set the burn to 0s." $cfgFile $field $raw) -}}
{{- end -}}
{{- $cores -}}
{{- end -}}

{{- /*
cloudbench.warmup.probeInt checks one integer probe field -- its type,
that it is whole, and a minimum -- and returns it. One definition rather
than six: these six fields became load-bearing chart values the moment a
guard started reading them, and a per-field copy of "is it an int" is how
one of the six ends up accepting a string.

A field that is absent reaches here as nil and is refused by name. That
matters more than it looks: a `probes` block an operator half-overrode
would otherwise render an EMPTY field, which Helm reports as a successful
render and the API server rejects afterwards -- a failure a long way from
its cause.

Takes: cfgFile, field, value, min.
*/ -}}
{{- define "cloudbench.warmup.probeInt" -}}
{{- $cfgFile := .cfgFile -}}
{{- $field := .field -}}
{{- $v := .value -}}
{{- $min := .min -}}
{{- if kindIs "invalid" $v -}}
{{- fail (printf "%s: %s is not set. Every field of a dialled service's `probes` block is read by the startup CPU burn's render-time guard (AD-26), and a field left out renders EMPTY -- which Helm reports as a successful render and the API server rejects afterwards, a long way from its cause. See values.yaml's \"Probe timings\"." $cfgFile $field) -}}
{{- end -}}
{{- if or (kindIs "string" $v) (kindIs "bool" $v) (kindIs "map" $v) (kindIs "slice" $v) -}}
{{- fail (printf "%s: %s = %v is a %s, not a whole number of seconds (or, for failureThreshold, of consecutive failures). Write it bare and unquoted. Every field of a dialled service's `probes` block is read by the startup CPU burn's render-time guard (AD-26), so this chart refuses a shape it cannot compute a bound from rather than rendering a probe Kubernetes will reject later." $cfgFile $field $v (kindOf $v)) -}}
{{- end -}}
{{- $n := float64 $v -}}
{{- if ne $n (floor $n) -}}
{{- fail (printf "%s: %s = %v is not a whole number. Kubernetes probe fields are integers." $cfgFile $field $v) -}}
{{- end -}}
{{- if lt $n (float64 $min) -}}
{{- fail (printf "%s: %s = %v is below its minimum of %v. Kubernetes rejects it, and the startup CPU burn's bound is computed from it (AD-26), so a value out of range here would produce a bound that means nothing." $cfgFile $field $v $min) -}}
{{- end -}}
{{- int64 $n -}}
{{- end -}}

{{- /*
cloudbench.warmup.probeBudget is the single definition of one probe's
deadline:

    initialDelaySeconds + (failureThreshold - 1) x periodSeconds

the EARLIER end of the one-period-wide window in which the kubelet can
act (AD-26): its prober ticker runs independently of
initialDelaySeconds, and Failure lands on the failureThreshold-th
consecutive failure, so a guard must take the earlier bound. It returns
the number AND the arithmetic that produced it, "<seconds>|<text>", so a
failure message cannot describe a bound other than the one that rejected
the value.

Takes: cfgFile, service, probe ("readiness"/"liveness"), fields.
*/ -}}
{{- define "cloudbench.warmup.probeBudget" -}}
{{- $cfgFile := .cfgFile -}}
{{- $svc := .service -}}
{{- $probe := .probe -}}
{{- $f := .fields -}}
{{- $base := printf "%s.probes.%s" $svc $probe -}}
{{- if not (kindIs "map" $f) -}}
{{- fail (printf "%s: %s is a %s, not a probe. It is a mapping of `initialDelaySeconds`, `periodSeconds` and `failureThreshold`, and the startup CPU burn's render-time bound is computed from exactly those three fields (AD-26) -- which is why they are values here rather than literals in the Deployment template." $cfgFile $base (kindOf $f)) -}}
{{- end -}}
{{- range $k, $v := $f -}}
{{- if not (has $k (list "initialDelaySeconds" "periodSeconds" "failureThreshold")) -}}
{{- fail (printf "%s: %s has an unknown key %q. A probe block here carries exactly `initialDelaySeconds`, `periodSeconds` and `failureThreshold` -- the three the burn's bound is computed from. Anything else would be ignored silently, including a misspelling of one of the three." $cfgFile $base $k) -}}
{{- end -}}
{{- end -}}
{{- $init := float64 (include "cloudbench.warmup.probeInt" (dict "cfgFile" $cfgFile "field" (printf "%s.initialDelaySeconds" $base) "value" $f.initialDelaySeconds "min" 0)) -}}
{{- $period := float64 (include "cloudbench.warmup.probeInt" (dict "cfgFile" $cfgFile "field" (printf "%s.periodSeconds" $base) "value" $f.periodSeconds "min" 1)) -}}
{{- $threshold := float64 (include "cloudbench.warmup.probeInt" (dict "cfgFile" $cfgFile "field" (printf "%s.failureThreshold" $base) "value" $f.failureThreshold "min" 1)) -}}
{{- $budget := addf $init (mulf (subf $threshold 1.0) $period) -}}
{{- printf "%v|%s = initialDelaySeconds %v + (failureThreshold %v - 1) x periodSeconds %v = %vs" $budget $base $init $threshold $period $budget -}}
{{- end -}}

{{- /*
cloudbench.warmup.validateProbes checks one dialled service's whole
`probes` block.

It runs for EVERY dial-capable service on every render, from that
service's own Deployment template, whether or not the service carries a
dial and whether or not it carries a burn. The six fields are rendered
into the manifests unconditionally, so a block that is absent, a scalar,
or missing one of its two probes must produce one of this file's named
failures rather than a raw Helm nil-pointer error naming an expression.

Takes: cfgFile, Values, service.
*/ -}}
{{- define "cloudbench.warmup.validateProbes" -}}
{{- $cfgFile := .cfgFile -}}
{{- $svc := .service -}}
{{- $p := (index .Values $svc).probes -}}
{{- if kindIs "invalid" $p -}}
{{- fail (printf "%s: %s.probes is not set. %s renders both of its probes from this block and the startup CPU burn's render-time bound is computed from it (AD-26), so it cannot be absent or overridden away -- see values.yaml's \"Probe timings\" for the shape it takes." $cfgFile $svc $svc) -}}
{{- end -}}
{{- if not (kindIs "map" $p) -}}
{{- fail (printf "%s: %s.probes is a %s, not a mapping of `readiness` and `liveness`. %s renders both probes from this block and the startup CPU burn's render-time bound is computed from it (AD-26), so it cannot be absent or overridden away -- see values.yaml's \"Probe timings\" for the shape it takes." $cfgFile $svc (kindOf $p) $svc) -}}
{{- end -}}
{{- range $k, $v := $p -}}
{{- if not (has $k (list "readiness" "liveness")) -}}
{{- fail (printf "%s: %s.probes has an unknown key %q. It carries exactly `readiness` and `liveness`." $cfgFile $svc $k) -}}
{{- end -}}
{{- end -}}
{{- range $probe := list "readiness" "liveness" -}}
{{- if not (hasKey $p $probe) -}}
{{- fail (printf "%s: %s.probes has no `%s` block. Both probes are rendered from this block, and the startup CPU burn is bounded against the TIGHTER of the two budgets (AD-26), so neither can be dropped -- a guard that silently fell back to the one that remained would be looser than the real deadline." $cfgFile $svc $probe) -}}
{{- end -}}
{{- /* Assigned away: only the budget's `fail`s are wanted here. */ -}}
{{- $_ := include "cloudbench.warmup.probeBudget" (dict "cfgFile" $cfgFile "service" $svc "probe" $probe "fields" (index $p $probe)) -}}
{{- end -}}
{{- end -}}

{{- /*
cloudbench.warmup.durationShape checks the SHAPE of one optional duration
key on a dial, if it is set at all, and nothing else.

Both `startupDelay` and `startupBurn` go through it, so one rule set
covers both and each names itself. The presence test is deliberately
"present, not null, not the empty string" rather than Helm truthiness: a
YAML `false`, `no` or `off` is falsey but is NOT a duration, so a
truthiness test would skip the check entirely and hand the string "false"
to the pod, which rejects it at startup -- a crash loop instead of the
render failure this file exists to give.

Takes: cfgFile, field, block, key.
*/ -}}
{{- define "cloudbench.warmup.durationShape" -}}
{{- $cfgFile := .cfgFile -}}
{{- $field := .field -}}
{{- $block := .block -}}
{{- $key := .key -}}
{{- if hasKey $block $key -}}
{{- $v := index $block $key -}}
{{- if not (kindIs "invalid" $v) -}}
{{- if not (and (kindIs "string" $v) (eq (toString $v) "")) -}}
{{- /* Assigned away: the template returns the converted seconds, and
       only its `fail` is wanted here. */ -}}
{{- $_ := include "cloudbench.warmup.seconds" (dict "cfgFile" $cfgFile "field" $field "value" $v) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- /*
cloudbench.warmup.burnShape is the dial-OFF path: a `startupBurn` (or
`startupDelay`) configured on a service whose dial is off wires nothing
and burns nothing -- today's rule for every warm-up key -- but its SHAPE
is still checked, so a value that could never work is reported when it is
written rather than the first time the dial is switched on.

Takes: cfgFile, service, warmup.
*/ -}}
{{- define "cloudbench.warmup.burnShape" -}}
{{- $cfgFile := .cfgFile -}}
{{- $base := printf "%s.warmup" .service -}}
{{- $w := .warmup -}}
{{- include "cloudbench.warmup.durationShape" (dict "cfgFile" $cfgFile "field" (printf "%s.startupDelay" $base) "block" $w "key" "startupDelay") -}}
{{- include "cloudbench.warmup.durationShape" (dict "cfgFile" $cfgFile "field" (printf "%s.startupBurn" $base) "block" $w "key" "startupBurn") -}}
{{- end -}}

{{- /*
cloudbench.warmup.validateBurn is AD-26's render-time MUST: the startup
CPU burn, bounded against this service's own rendered probe fields.

The burn blocks before the pod's HTTP server starts, so a burning pod
answers nothing at all -- a probe connection sits unanswered in the
accept backlog. Its wall-clock cost is therefore the whole exposure, and
that cost is the configured CPU-seconds divided by the container's
rendered CPU limit, CAPPED AT ONE CORE -- the burn is a single goroutine
metering its own consumed CPU time, so it cannot accrue more than one
CPU-second per wall-clock second however large the limit is. Both probe
budgets are computed, the TIGHTER one governs, and a burn whose
wall-clock cost exceeds it is refused.

Nothing here is a constant: lower a probe's periodSeconds and the ceiling
tightens; raise the CPU limit and it loosens. chart_test.go pins both.

Takes: cfgFile, Values, service, warmup.
*/ -}}
{{- define "cloudbench.warmup.validateBurn" -}}
{{- $cfgFile := .cfgFile -}}
{{- $svc := .service -}}
{{- $w := .warmup -}}
{{- $base := printf "%s.warmup" $svc -}}
{{- $field := printf "%s.startupBurn" $base -}}

{{- /* Shape first, always -- including for a falsey non-string. */ -}}
{{- include "cloudbench.warmup.durationShape" (dict "cfgFile" $cfgFile "field" $field "block" $w "key" "startupBurn") -}}

{{- $raw := "" -}}
{{- if hasKey $w "startupBurn" -}}
{{- if and (not (kindIs "invalid" $w.startupBurn)) (kindIs "string" $w.startupBurn) -}}
{{- $raw = $w.startupBurn -}}
{{- end -}}
{{- end -}}
{{- if $raw -}}
{{- $burn := float64 (trim (include "cloudbench.warmup.seconds" (dict "cfgFile" $cfgFile "field" $field "value" $raw))) -}}
{{- if gt $burn 0.0 -}}
{{- $limitField := printf "%s.resources.limits.cpu" $svc -}}
{{- $cores := float64 (trim (include "cloudbench.warmup.cpuCores" (dict "cfgFile" $cfgFile "field" $limitField "value" (dig "resources" "limits" "cpu" "" (index .Values $svc))))) -}}
{{- /* The divisor is the rendered limit CAPPED AT ONE CORE. The burn is a
       single goroutine metering its own process's consumed CPU time, so it
       cannot accrue more than one CPU-second per wall-clock second however
       many cores the limit allows: at `limits.cpu: 2` a 20s burn still
       blocks ~20s, not 10s. Dividing by the raw figure above one core
       would model LESS wall clock than really elapses, which is an
       inverted safety hole -- it is the direction that lets a burn render
       and then outlast its own probe budget. */ -}}
{{- $divisor := $cores -}}
{{- if gt $divisor 1.0 -}}
{{- $divisor = 1.0 -}}
{{- end -}}
{{- $wall := divf $burn $divisor -}}
{{- $readiness := splitList "|" (include "cloudbench.warmup.probeBudget" (dict "cfgFile" $cfgFile "service" $svc "probe" "readiness" "fields" (dig "probes" "readiness" "" (index .Values $svc)))) -}}
{{- $liveness := splitList "|" (include "cloudbench.warmup.probeBudget" (dict "cfgFile" $cfgFile "service" $svc "probe" "liveness" "fields" (dig "probes" "liveness" "" (index .Values $svc)))) -}}
{{- $readinessBudget := float64 (index $readiness 0) -}}
{{- $livenessBudget := float64 (index $liveness 0) -}}
{{- $budget := $readinessBudget -}}
{{- $selected := "readiness" -}}
{{- if lt $livenessBudget $readinessBudget -}}
{{- $budget = $livenessBudget -}}
{{- $selected = "liveness" -}}
{{- end -}}
{{- if gt $wall $budget -}}
{{- /* The remedy only offers a bigger CPU limit while a bigger limit can
       actually help -- that is, while the divisor is still below one core.
       Past one core it buys the burn nothing, so suggesting it would send
       an operator to raise a limit and watch the render fail again. */ -}}
{{- $capNote := "" -}}
{{- $remedy := printf "Fix it by lowering %s to at most %vs of CPU time." $field (mulf $budget $divisor) -}}
{{- if lt $cores 1.0 -}}
{{- $remedy = printf "Fix it by lowering %s to at most %vs of CPU time, or by raising %s -- up to 1 core, past which a bigger limit buys the burn no extra room." $field (mulf $budget $divisor) $limitField -}}
{{- else if gt $cores 1.0 -}}
{{- $capNote = printf " The divisor is CAPPED at 1 core even though %s = %v core(s): the burn is a single goroutine metering its own consumed CPU time, so it cannot accrue more than one CPU-second per wall-clock second however many cores the limit allows -- a bigger limit buys it no extra room." $limitField $cores -}}
{{- end -}}
{{- fail (printf "%s: %s = %q would leave %s answering nothing for %vs of wall clock, past its own %s probe budget of %vs. The burn's figure is CPU-SECONDS, and %s = %v core(s) is what converts it: %v CPU-second(s) / %v core(s) = %vs of wall clock.%s The pod answers nothing at all while it burns, not even a probe, because the burn runs to completion before the HTTP server starts (AD-26). Both candidate budgets, computed from the probe fields this same chart renders: %s; %s -- the tighter of the two governs, which here is %s. %s Do NOT widen a probe to buy the burn room: that trades this render failure for a pod that silently drops out of the Service's endpoints, or crash-loops, in the cluster." $cfgFile $field $raw $svc $wall $selected $budget $limitField $cores $burn $divisor $wall $capNote (index $readiness 1) (index $liveness 1) $selected $remedy) -}}
{{- end -}}
{{- end -}}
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

Takes: Values, service, warmup (that service's .Values.<service>.warmup).
Values is needed because AD-26's burn bound is computed from this
service's own rendered CPU limit and probe fields, not from the dial
block alone.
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
{{- if not (has $k (list "enabled" "startupDelay" "startupBurn" "cpu" "requestTime")) -}}
{{- fail (printf "%s: %s has an unknown key %q. The dial carries exactly `enabled`, `startupDelay`, `startupBurn`, `cpu` and `requestTime`." $cfgFile $base $k) -}}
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
       position. Checked through durationShape rather than inline, so the
       "falsey but not a duration" case (`startupDelay: false`) is refused
       here rather than reaching the pod -- see that template. */ -}}
{{- include "cloudbench.warmup.durationShape" (dict "cfgFile" $cfgFile "field" (printf "%s.startupDelay" $base) "block" $w "key" "startupDelay") -}}

{{- /* startupBurn: shape, and AD-26's render-time bound against this
       service's own probe budgets. The only guard in this file that reads
       anything outside the dial block. */ -}}
{{- include "cloudbench.warmup.validateBurn" (dict "cfgFile" $cfgFile "Values" .Values "service" $svc "warmup" $w) -}}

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
