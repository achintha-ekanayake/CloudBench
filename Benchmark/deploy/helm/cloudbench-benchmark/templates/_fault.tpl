{{- /*
templates/_fault.tpl -- the render-time bound on the latency fault's
magnitude (SPEC-observable-latency-fault CAP-2, AD-14).

Why this file exists at all. AD-14 specifies `latency` as a CONFIGURABLE
delay via tc/netem; cmd/fault-daemon compiled one magnitude in (250ms) and
nothing held it against the probe a faulted pod has to survive. The probe
wins: E1 run 20261214T154235Z-e1 recorded catalog's replicas_ready falling
to 0 of 3 under that delay, Prometheus stopped scraping unready endpoints,
and offered_rate and served_throughput both read 0.00 -- the fault silenced
the very RED channel it exists to be visible in. The delay is now a value,
and a value needs a bound.

Why a render failure rather than a corrected value: the failure mode is
silent. A pod that leaves its Service's endpoints under a fault is not an
error anywhere -- get_fault_status still reports the fault applied, the
workload generator still reports its offered rate, and the only symptom is
a metrics series going to zero, which reads exactly like a measurement.
Worse, a delayed /healthz missing its own timeout RESTARTS the container,
and conformance/README.md's refusal 4 throws out any E1 run showing a
restart on the request path.

What this file bounds: faultDaemon.latencyDelay, against the per-probe
TIMEOUT of every faultable service. It deliberately does NOT reuse
cloudbench.warmup.probeBudget, which computes initialDelaySeconds +
(failureThreshold - 1) x periodSeconds -- a STARTUP deadline, 12s for
catalog. A fault applies to a pod long past that window, and a steady-state
network fault is bounded by how long one probe round trip may take, not by
how long a pod had to become ready. Reusing it would compare a delay
against a deadline it has nothing to do with and pass delays about 12x too
large. _bmad-output/specs/spec-observable-latency-fault/probe-budgets.md
derives WHICH QUANTITY this is and why probeBudget is the wrong one. It
does NOT derive the multiplier below: its cost table models only the
kubelet-to-pod path and calls 2 x d a floor, which understates every
service whose readiness probe pings a dependency. The multiplier's own
derivation lives at cloudbench.fault.probeCostMultiplier in this file.

Every message names this file: Helm attributes a `fail` to whichever
template was rendering when it fired, which for this guard is
fault-daemon-daemonset.yaml -- a file with no guard in it. Same precedent
as templates/_warmup.tpl and templates/prometheus-config.yaml.
*/ -}}

{{- /*
cloudbench.fault.services is the list of services a fault can target, and
the single definition of it here. It mirrors the control-plane's own
authority -- faultinject.isDomainServiceTarget accepts any domain service
in the Metadata declaration, i.e. the four scale.go lists as
scalableServices -- and NOT cloudbench.warmup.services, which is the three
DIALLED services. `orders` carries no warm-up dial and never will, but it
is a perfectly valid fault target under AD-18, so a bound that skipped it
would cover three faultable services out of four.

control-plane is not a fault target and is deliberately absent.
*/ -}}
{{- define "cloudbench.fault.services" -}}
frontend catalog checkout orders
{{- end -}}

{{- /*
cloudbench.fault.probeTimeoutSeconds is the per-probe timeout the bound is
measured against, and the one figure in this file that is NOT read from the
chart.

It is Kubernetes' own default of 1 second, stated here by value because no
template renders `timeoutSeconds` and the `probes:` block cannot express
it: values.yaml defines that block as a closed three-key set
(initialDelaySeconds, periodSeconds, failureThreshold), and
cloudbench.warmup.probeBudget rejects any fourth key by name. None of the
three it does carry bears on a per-probe timeout -- they decide how fast a
pod leaves its Service once probes are ALREADY failing, not whether a probe
fails.

This is a deviation from AD-26's "never a figure typed into the guard", and
it is stated rather than hidden. Whoever makes timeoutSeconds configurable
MUST teach this template to read it: take the service's own rendered field
here and keep the default only as the fallback for a probe that omits it.
The per-probe, per-service structure below exists so that stays a one-line
edit rather than a redesign.

Takes: service, probe -- both unused today, and present so a caller already
asks the question per service.
*/ -}}
{{- define "cloudbench.fault.probeTimeoutSeconds" -}}
1
{{- end -}}

{{- /*
cloudbench.fault.probeCostMultiplier is how many times the configured delay
one kubelet probe round trip costs. It is a PLACEHOLDER, and the figure a
recorded run produces replaces it.

Where 6 comes from. faultexec.go applies `tc qdisc add dev eth0 root netem
delay <d>` -- an EGRESS root qdisc, so only packets leaving the pod are
delayed. On the kubelet<->pod path that is the SYN-ACK and the response,
about 2 x d, which is what probe-budgets.md counts. That is a FLOOR, not
the cost, because a readiness handler's own egress round trips pay the
delay too, and three of the four services have one:

  frontend  2d  -- /healthz only, no /readyz at all
  checkout  2d  -- /readyz reads a NATS connection status in memory
  orders    3d  -- /readyz pings Postgres
  catalog   4d  -- /readyz pings Postgres AND Redis (cmd/catalog/main.go)

6 sits above catalog's counted 4 with headroom for a cold connection pool
re-dial or queueing under load, and it over-rejects for frontend and
checkout, which is the safe direction: the cost of being too strict is a
render failure an author reads, and the cost of being too loose is a
silently empty Service.

It MUST refuse 250ms, and measurement rather than arithmetic is why: at 4 x
250ms catalog lands exactly on its 1s timeout, and the run of record shows
all three of its pods leaving the Service. A multiplier that admitted that
value would be calibrated against something already refuted.

Rejected alternatives, recorded so they are not re-proposed: a per-service
multiplier (2/2/3/4) -- four figures a chart cannot verify, three of them
unmeasured, and silently invalidated the day someone adds a dependency ping
to a readiness handler; and a chart VALUE -- a safety bound an operator can
dial away to nothing.
*/ -}}
{{- define "cloudbench.fault.probeCostMultiplier" -}}
6
{{- end -}}

{{- /*
cloudbench.fault.validateProbes checks that one faultable service's
`probes` block is readable by the bound below.

It duplicates cloudbench.warmup.validateProbes' checks for the three
dialled services, and that is deliberate rather than overlooked: that
template runs from each DIALLED service's Deployment and explains every
failure in terms of the startup CPU burn, which would be a false statement
about `orders`. More importantly, a bound must not depend on another
guard having run -- if the warm-up guard were ever scoped down, this one
would start reading nil fields and computing a bound from nothing.

Takes: cfgFile, Values, service.
*/ -}}
{{- define "cloudbench.fault.validateProbes" -}}
{{- $cfgFile := .cfgFile -}}
{{- $svc := .service -}}
{{- $p := (index .Values $svc).probes -}}
{{- if kindIs "invalid" $p -}}
{{- fail (printf "%s: %s.probes is not set. %s is a faultable service (AD-18), and the latency fault's render-time bound is computed per service from its own probe fields, so this block cannot be absent or overridden away -- see values.yaml's \"Probe timings\"." $cfgFile $svc $svc) -}}
{{- end -}}
{{- if not (kindIs "map" $p) -}}
{{- fail (printf "%s: %s.probes is a %s, not a mapping of `readiness` and `liveness`. The latency fault's bound reads both probes of every faultable service (AD-18) and takes the tighter, so a scalar here leaves it nothing to compute from." $cfgFile $svc (kindOf $p)) -}}
{{- end -}}
{{- range $probe := list "readiness" "liveness" -}}
{{- if not (hasKey $p $probe) -}}
{{- fail (printf "%s: %s.probes has no `%s` block. The latency fault is bounded against the TIGHTER of a service's two probes, because a delayed /healthz RESTARTS the container -- strictly worse than losing the endpoints, and conformance/README.md's refusal 4 throws out any E1 run showing a restart on the request path. A guard that silently fell back to the probe that remained would be looser than the real deadline." $cfgFile $svc $probe) -}}
{{- end -}}
{{- if not (kindIs "map" (index $p $probe)) -}}
{{- fail (printf "%s: %s.probes.%s is a %s, not a probe. It is a mapping of `initialDelaySeconds`, `periodSeconds` and `failureThreshold`; %s renders its probes from it and the latency fault's bound is computed per probe from it." $cfgFile $svc $probe (kindOf (index $p $probe)) $svc) -}}
{{- end -}}
{{- $f := index $p $probe -}}
{{- $base := printf "%s.probes.%s" $svc $probe -}}
{{- range $k, $v := $f -}}
{{- if not (has $k (list "initialDelaySeconds" "periodSeconds" "failureThreshold")) -}}
{{- fail (printf "%s: %s has an unknown key %q. A probe block here carries exactly `initialDelaySeconds`, `periodSeconds` and `failureThreshold`. Anything else is ignored silently, including a misspelling of one of the three -- and including `timeoutSeconds`, which is the field this guard's bound is measured against and which the chart deliberately does not render: see cloudbench.fault.probeTimeoutSeconds before adding it, because both this guard and cloudbench.warmup.probeBudget would have to be taught to read it." $cfgFile $base $k) -}}
{{- end -}}
{{- end -}}
{{- /* The three fields are checked but not used by the bound below, which
       reads a per-probe timeout instead. They are checked because THIS
       guard is the only reader of orders' block -- orders is faultable and
       never dialled, so cloudbench.warmup.validateProbes never sees it --
       and an unchecked field renders an empty probe the API server rejects
       a long way from its cause. Assigned away: only the `fail`s are
       wanted. */ -}}
{{- $reason := printf "Every field of a faultable service's `probes` block is rendered into its Deployment and read by the latency fault's render-time guard (AD-14, AD-18)." -}}
{{- $_ := include "cloudbench.probe.int" (dict "cfgFile" $cfgFile "field" (printf "%s.initialDelaySeconds" $base) "value" $f.initialDelaySeconds "min" 0 "reason" $reason) -}}
{{- $_ = include "cloudbench.probe.int" (dict "cfgFile" $cfgFile "field" (printf "%s.periodSeconds" $base) "value" $f.periodSeconds "min" 1 "reason" $reason) -}}
{{- $_ = include "cloudbench.probe.int" (dict "cfgFile" $cfgFile "field" (printf "%s.failureThreshold" $base) "value" $f.failureThreshold "min" 1 "reason" $reason) -}}
{{- end -}}
{{- end -}}

{{- /*
cloudbench.fault.validateLatencyDelay is the guard: it refuses a configured
delay whose modelled per-probe cost would breach any faultable service's own
probe timeout.

It runs ONCE per render, from fault-daemon-daemonset.yaml -- the template
that carries the value. Per service would fire it four times and attribute
the failure to whichever Deployment happened to render last.

Takes: cfgFile, Values.
*/ -}}
{{- define "cloudbench.fault.validateLatencyDelay" -}}
{{- $cfgFile := .cfgFile -}}
{{- $field := "faultDaemon.latencyDelay" -}}
{{- $raw := (.Values.faultDaemon).latencyDelay -}}
{{- $reason := printf "%s is the delay tc/netem applies to a `latency` fault's target (AD-14). This chart converts it to seconds to compare it against the probe timeout a faulted pod has to keep answering inside, so it has to be a duration this chart can compare." $field -}}
{{- $delay := float64 (trim (include "cloudbench.duration.seconds" (dict "cfgFile" $cfgFile "field" $field "value" $raw "reason" $reason))) -}}

{{- /* The shared parser accepts every spelling this chart orders durations
       in (ns/us/µs/ms/s/m/h). `tc` does not: iproute2's own get_time
       accepts s/sec/secs, ms/msec/msecs and us/usec/usecs and nothing else,
       so `netem delay 1000ns` and `netem delay 500µs` are rejected by the
       tool this value is ultimately an argument to -- per request, as a 500
       from one pod, inside a fault window an operator is already measuring.
       This value is therefore narrowed further than the parser: ms or s
       only, which also refuses m/h here with a clear message rather than
       by the cost bound further down. The sub-millisecond FLOOR is a
       separate check below, not a consequence of this one: "0.5ms" is a
       legal ms spelling. */ -}}
{{- if not (regexMatch "^[0-9]+(\\.[0-9]+)?(ms|s)$" (toString $raw)) -}}
{{- fail (printf "%s: %s = %q is not a spelling `tc` can read. Write it in milliseconds or seconds (100ms, 0.5s, 1s): iproute2's own get_time accepts s/sec/secs, ms/msec/msecs and us/usec/usecs only, so ns and µs reach `netem delay` and are rejected there -- per request, as a 500 from one pod, inside a fault window somebody is already measuring. m and h are refused here rather than by the cost bound below, which would reject them anyway with a less useful message. Note that `us` IS a spelling tc reads; it is refused here only because this chart orders durations in ms and s, and anything it could express is below the floor checked next." $cfgFile $field $raw) -}}
{{- end -}}

{{- /* Zero is refused rather than treated as an off position, which is the
       one place this guard is stricter than the arithmetic needs. `tc ...
       netem delay 0ms` is a LEGAL no-op qdisc: it applies cleanly, so
       inject() succeeds, get_fault_status reports the fault active and an
       E1 run would record a fault window in which nothing was perturbed --
       agreement between every component and the request path untouched.
       cmd/fault-daemon refuses it too (validateLatencyDelay), but there it
       is a cluster-wide DaemonSet crash loop; here it is one message. */ -}}
{{- /* The floor, checked separately from the spelling above because a
       fractional ms ("0.5ms", "0.001ms") is a legal spelling that the
       regex accepts. It exists for the same reason the zero check below
       does, one step weaker: the measured healthy p95 on the request path
       is 4.75ms (E1 run 20261214T154235Z-e1), so a delay an order of
       magnitude under it perturbs nothing a measurement can see, while
       inject() still succeeds and get_fault_status still reports a fault
       active. 1ms is the floor rather than the p95 itself because what a
       given delay actually does to p95 has not been measured yet -- that
       is Story 2 -- and a bound sized from a figure nobody has measured
       would be the invented constant this project refuses. */ -}}
{{- if and (gt $delay 0.0) (lt $delay 0.001) -}}
{{- fail (printf "%s: %s = %q is below this chart's 1ms floor. The measured healthy p95 on the request path is 4.75ms (E1 run 20261214T154235Z-e1), so a sub-millisecond delay perturbs nothing a measurement can see -- while inject() still succeeds and get_fault_status still reports a fault active, which is the same shape of lie the zero check refuses. If you are trying to run without a fault, do not inject one; if you are trying to find the smallest delay that shows up, that is a measurement (Story 2), not a chart value." $cfgFile $field $raw) -}}
{{- end -}}

{{- if le $delay 0.0 -}}
{{- fail (printf "%s: %s = %q is not positive. `tc ... netem delay 0ms` is a legal no-op qdisc, so a zero delay would apply cleanly and report a fault as active while leaving the request path untouched -- inject(), get_fault_status and a conformance run would all agree a fault was running, and nothing would have been perturbed. There is no off position for this value; to run without faults, do not inject one." $cfgFile $field $raw) -}}
{{- end -}}

{{- $multiplier := float64 (trim (include "cloudbench.fault.probeCostMultiplier" (dict))) -}}
{{- $cost := mulf $delay $multiplier -}}

{{- /* The loop finds the TIGHTEST probe timeout among the faultable
       services and remembers which service and probe carry it, rather than
       failing on the first service that breaches. Two reasons. The timeouts
       are all equal today, so failing on the first would name whichever
       service happens to be first in the list -- and then attribute the
       modelled cost to it, which would be a false statement about a service
       whose probe makes no dependency calls at all (frontend's readiness is
       a static /healthz). And the cost itself is a property of the delay and
       one uniform multiplier, not of the service named: it is sized for the
       most expensive probe among them, so it OVER-states the cost for the
       cheaper ones. That is the safe direction, and the message says so
       rather than implying a per-service measurement nobody has made. */ -}}
{{- /* The tie-break is catalog, not list order. Every timeout is equal at
       1s today, so a strict `<` lands on whichever service comes first --
       frontend, whose readiness is a static /healthz and whose real cost
       this multiplier over-states. Naming it as the service that bound the
       value, in a message that then explains the over-statement, is the
       confusing outcome this loop exists to avoid. catalog is the service
       the multiplier was actually sized for (4 delayed hops), so on a tie
       it is the honest one to name. A genuinely tighter timeout elsewhere
       still wins outright. */ -}}
{{- $tieBreak := "catalog" -}}
{{- $tightest := -1.0 -}}
{{- $boundBy := "" -}}
{{- $boundProbe := "" -}}
{{- range $svc := splitList " " (trim (include "cloudbench.fault.services" (dict))) -}}
{{- include "cloudbench.fault.validateProbes" (dict "cfgFile" $cfgFile "Values" $.Values "service" $svc) -}}
{{- range $probe := list "readiness" "liveness" -}}
{{- $timeout := float64 (trim (include "cloudbench.fault.probeTimeoutSeconds" (dict "service" $svc "probe" $probe))) -}}
{{- if or (lt $tightest 0.0) (lt $timeout $tightest) (and (eq $timeout $tightest) (eq $svc $tieBreak) (ne $boundBy $tieBreak)) -}}
{{- $tightest = $timeout -}}
{{- $boundBy = $svc -}}
{{- $boundProbe = $probe -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- if gt $cost $tightest -}}
{{- $ceilingMs := floor (mulf (divf $tightest $multiplier) 1000.0) -}}
{{- $threshold := dig "probes" $boundProbe "failureThreshold" "its failureThreshold" (index $.Values $boundBy) -}}
{{- fail (printf "%s: %s = %q models a per-probe cost of %vs, past the %vs any probe of a faultable service is allowed. The arithmetic: %vs of delay x %v = %vs, against the tightest timeoutSeconds among the faultable services, %vs -- carried by %s's %s probe, and shared by all four of them today at Kubernetes' default. The multiplier counts the packets one probe pays the delay on: netem is applied as an EGRESS root qdisc (faultexec.go), so a probe is delayed on the SYN-ACK and the response but not on the SYN or the request, AND a /readyz handler's own dependency pings are delayed too -- catalog's pings Postgres and Redis, which is 4 x the delay before any queueing. One conservative multiplier is used for every service, sized for the most expensive probe among them, so it OVER-states the cost for a service whose probe makes no dependency calls (frontend's readiness is a static /healthz); that is the safe direction, and no per-service figure has been measured. What is at stake: a readiness probe that times out %v consecutive times takes the pod out of its Service's endpoints, Prometheus stops scraping unready endpoints, and offered_rate and served_throughput read 0.00 -- the fault silences the channel it exists to be visible in (measured: E1 run 20261214T154235Z-e1, replicas_ready 0 of 3 at 250ms). On a liveness probe the same timeout RESTARTS the container instead, which conformance/README.md's refusal 4 throws out an entire run for. Fix it by lowering %s to at most %vms. Do NOT widen a probe to buy the delay room: that trades this render failure for a pod that silently leaves its Service, or crash-loops, in a cluster -- the same rule values.yaml states for the startup CPU burn." $cfgFile $field $raw $cost $tightest $delay $multiplier $cost $tightest $boundBy $boundProbe $threshold $field $ceilingMs) -}}
{{- end -}}
{{- end -}}
