package k8sclient

// Chart-render tests for templates/_fault.tpl -- the render-time bound on
// the latency fault's magnitude (SPEC-observable-latency-fault CAP-1/CAP-2,
// AD-14) -- and for the orders probe timings that bound reads.
//
// A separate file from chart_test.go deliberately, following
// hpa_chart_test.go's own reasoning: that file is past 3,500 lines and the
// epic-8 retrospective already asks for it to be split, so new chart
// coverage starts outside it. The shared render helpers (renderChart,
// renderChartWithValues, renderChartExpectingError, probeTimings,
// probeBlockValues, findRenderedFile) live in chart_test.go and are used
// from here -- same package, nothing duplicated.
//
// What these tests are protecting, in order of how quietly it would break:
//
//  1. A delay that empties a Service. The measured failure this guard
//     exists for: at 250ms, E1 run 20261214T154235Z-e1 recorded catalog's
//     replicas_ready at 0 of 3 with offered_rate and served_throughput both
//     0.00 -- a fault that silenced the channel it exists to be visible in,
//     while every component still agreed a fault was active. A guard that
//     admitted that value again would be indistinguishable from no guard.
//  2. The bound being arithmetic rather than a comment. It is pinned at its
//     boundary either side, not merely well inside and well outside, so a
//     multiplier or timeout quietly changed is a failing test.
//  3. The configured delay actually reaching the DaemonSet's argv. A value
//     the chart validates and then does not pass is a guard protecting
//     nothing.
//  4. A faultable service the guard cannot read failing BY NAME, rather
//     than as a Helm nil-pointer error naming an expression -- which is
//     what `orders.probes` overridden away produced before the check was
//     included from orders-deployment.yaml itself.

import (
	"strings"
	"testing"
)

// latencyDelayValues sets faultDaemon.latencyDelay, which is what every
// test here is ultimately about.
func latencyDelayValues(t *testing.T, vals map[string]any, delay any) {
	t.Helper()
	fd, ok := vals["faultDaemon"].(map[string]any)
	if !ok {
		t.Fatalf("values[\"faultDaemon\"] is %T, want map", vals["faultDaemon"])
	}
	fd["latencyDelay"] = delay
}

// TestLoadEmbeddedChart_LatencyDelayReachesTheDaemonSet covers CAP-1: the
// rendered DaemonSet carries the configured value, not a magnitude compiled
// into the binary. The override case is what proves the arg is rendered
// from values rather than written as a literal that happens to match the
// default.
func TestLoadEmbeddedChart_LatencyDelayReachesTheDaemonSet(t *testing.T) {
	shipped := findRenderedFile(t, renderChart(t), "fault-daemon-daemonset.yaml")
	if !strings.Contains(shipped, "--latency-delay") {
		t.Errorf("DaemonSet does not pass --latency-delay at all:\n%s", shipped)
	}
	if !strings.Contains(shipped, `"100ms"`) {
		t.Errorf("DaemonSet does not carry the shipped 100ms placeholder:\n%s", shipped)
	}

	// 120ms is inside the bound and is not any default anywhere, so a
	// hardcoded arg cannot pass this.
	overridden := findRenderedFile(t, renderChartWithValues(t, func(vals map[string]any) {
		latencyDelayValues(t, vals, "120ms")
	}), "fault-daemon-daemonset.yaml")
	if !strings.Contains(overridden, `"120ms"`) {
		t.Errorf("DaemonSet does not carry an overridden latencyDelay -- the arg is still a literal:\n%s", overridden)
	}
	if strings.Contains(overridden, `"100ms"`) {
		t.Errorf("DaemonSet still carries the default alongside the override:\n%s", overridden)
	}
}

// TestLoadEmbeddedChart_LatencyDelayWithinBound is the accepted side of the
// matrix, including the boundary. 166ms is the largest value that renders:
// 0.166 x 6 = 0.996s against a 1s timeout. Pinned AT the boundary rather
// than only well inside it, because the comparison is `cost > timeout` on
// floats -- exactly-at must pass, or the ceiling the guard's own message
// quotes ("at most 166ms") is off by one millisecond.
func TestLoadEmbeddedChart_LatencyDelayWithinBound(t *testing.T) {
	// 1ms is the floor's own boundary and has to pass, or the floor the
	// guard's message quotes is off by one; 166ms is the cost bound's.
	for _, delay := range []string{"1ms", "100ms", "150ms", "166ms"} {
		t.Run(delay, func(t *testing.T) {
			rendered := renderChartWithValues(t, func(vals map[string]any) {
				latencyDelayValues(t, vals, delay)
			})
			ds := findRenderedFile(t, rendered, "fault-daemon-daemonset.yaml")
			if !strings.Contains(ds, `"`+delay+`"`) {
				t.Errorf("DaemonSet does not carry %q:\n%s", delay, ds)
			}
		})
	}
}

// TestLoadEmbeddedChart_LatencyDelayOverBound is the guard itself. 167ms is
// the other half of the boundary pin (1.002s against 1s); 250ms is the
// value a measured run already refuted and the single most important row
// in this file.
func TestLoadEmbeddedChart_LatencyDelayOverBound(t *testing.T) {
	cases := []struct {
		name      string
		delay     string
		wantTexts []string
	}{
		{
			name:  "one millisecond past the boundary",
			delay: "167ms",
			wantTexts: []string{
				"faultDaemon.latencyDelay",
				`"167ms"`,
				"1.002s",      // the cost it models
				"x 6",         // the multiplier, by value
				"1s",          // the timeout it breaches
				"at most 166", // the remedy, computed from both
				"templates/_fault.tpl",
			},
		},
		{
			name:  "the measured failure",
			delay: "250ms",
			wantTexts: []string{
				`"250ms"`,
				"1.5s",
				// Which service and which of its probes carries the budget
				// that rejected it. The timeouts are equal across all four
				// today, so the selection tie-breaks toward catalog -- the
				// service the multiplier was actually sized for -- rather
				// than toward whichever service is first in the list, whose
				// static /healthz the multiplier over-states. An author who
				// cannot tell which probe bound the value cannot check the
				// claim, and one pointed at the wrong probe checks it
				// against the wrong handler.
				"catalog",
				"readiness",
				"shared by all four",
				"templates/_fault.tpl",
				// The message has to carry the evidence, not just the
				// arithmetic: this value is refused because a run showed it
				// emptying a Service, and an author who does not know that
				// will simply widen a probe instead.
				"20261214T154235Z-e1",
				"replicas_ready 0 of 3",
				"Do NOT widen a probe",
			},
		},
		{
			// Far past, to prove nothing about the guard is boundary-only.
			name:      "an order of magnitude past",
			delay:     "2s",
			wantTexts: []string{`"2s"`, "12s"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				latencyDelayValues(t, vals, tc.delay)
			})
			got := err.Error()
			for _, want := range tc.wantTexts {
				if !strings.Contains(got, want) {
					t.Errorf("render error does not mention %q:\n%s", want, got)
				}
			}
		})
	}
}

// TestLoadEmbeddedChart_LatencyDelayNonPositive pins the one place the
// guard is stricter than its own arithmetic needs. `tc ... netem delay 0ms`
// is a LEGAL no-op qdisc: it applies cleanly, so inject() succeeds,
// get_fault_status reports the fault active, and a conformance run records
// a fault window in which nothing was perturbed. Agreement everywhere and
// an untouched request path is the worst outcome available here, so zero is
// refused rather than treated as an off position.
func TestLoadEmbeddedChart_LatencyDelayNonPositive(t *testing.T) {
	// 0s and 0ms only: "0h" is no longer a spelling this value accepts at
	// all, so it is refused one check earlier, by the spelling rule.
	for _, delay := range []string{"0s", "0ms"} {
		t.Run(delay, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				latencyDelayValues(t, vals, delay)
			})
			got := err.Error()
			if !strings.Contains(got, "is not positive") {
				t.Errorf("render error does not refuse a non-positive delay:\n%s", got)
			}
			if !strings.Contains(got, "no-op qdisc") {
				t.Errorf("render error does not say why zero is dangerous rather than merely useless:\n%s", got)
			}
		})
	}
}

// TestLoadEmbeddedChart_LatencyDelayBelowTheFloor covers the hole the
// spelling rule does not close. A fractional millisecond is a legal ms
// spelling, so "0.5ms" parses, matches, and would otherwise render -- a
// delay an order of magnitude under the measured 4.75ms healthy p95, which
// perturbs nothing a measurement can see while inject() still succeeds and
// get_fault_status still reports a fault active. The first version of the
// spelling rule claimed to floor the value as a side effect; it did not,
// and these rows are why the floor is now its own check.
func TestLoadEmbeddedChart_LatencyDelayBelowTheFloor(t *testing.T) {
	for _, delay := range []string{"0.5ms", "0.001ms", "0.0001s"} {
		t.Run(delay, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				latencyDelayValues(t, vals, delay)
			})
			got := err.Error()
			if !strings.Contains(got, "below this chart's 1ms floor") {
				t.Errorf("render error does not name the floor:\n%s", got)
			}
			if !strings.Contains(got, "4.75ms") {
				t.Errorf("render error does not state the measured p95 the floor is reasoned from:\n%s", got)
			}
		})
	}
}

// TestLoadEmbeddedChart_LatencyDelayNotSet covers the operator who removed
// the block rather than mistyped the value. Without its own branch the
// shared parser reports it as a type error -- "= <nil> is a invalid, not a
// duration string. Write it quoted..." -- which is ungrammatical and tells
// someone who deleted a key to fix its quoting.
func TestLoadEmbeddedChart_LatencyDelayNotSet(t *testing.T) {
	for _, name := range []string{"the key removed", "the whole block removed"} {
		t.Run(name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				if name == "the key removed" {
					delete(vals["faultDaemon"].(map[string]any), "latencyDelay")
					return
				}
				delete(vals, "faultDaemon")
			})
			got := err.Error()
			if !strings.Contains(got, "faultDaemon.latencyDelay is not set") {
				t.Errorf("render error does not report the value as absent:\n%s", got)
			}
			if strings.Contains(got, "not a duration string") {
				t.Errorf("render error reports an absent value as a type error:\n%s", got)
			}
		})
	}
}

// TestLoadEmbeddedChart_LatencyDelayMalformed covers the spellings a
// values file can carry. The bare-number row matters most: YAML reads
// `latencyDelay: 250` as an int, which would reach tc as "250" and fail
// per-request inside a fault injection rather than at render time.
func TestLoadEmbeddedChart_LatencyDelayMalformed(t *testing.T) {
	cases := []struct {
		name     string
		delay    any
		wantText string
	}{
		{"a bare number", 250, "not a duration string"},
		{"a quoted bare number", "250", "not a duration this chart can order"},
		{"not a duration at all", "fast", "not a duration this chart can order"},
		{"Go's compound form", "1m30s", "not a duration this chart can order"},
		{"negative", "-10ms", "is negative"},
		// Valid Go durations that `tc` itself rejects: iproute2's get_time
		// accepts s/ms/us spellings only, so these parse here and fail at
		// `netem delay` -- per request, inside a measured fault window.
		{"nanoseconds", "1000ns", "not a spelling `tc` can read"},
		{"microseconds spelled with a mu", "500\u00b5s", "not a spelling `tc` can read"},
		// us IS valid for tc, and is refused for the other reason: the
		// measured healthy p95 is 4.75ms, so sub-millisecond is as
		// undetectable as no delay at all.
		{"below the millisecond floor", "500us", "not a spelling `tc` can read"},
		// Refused by spelling rather than by the cost bound, which would
		// reject them anyway with a less useful message.
		{"minutes", "1m", "not a spelling `tc` can read"},
		{"falsey but not a duration", false, "not a duration string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				latencyDelayValues(t, vals, tc.delay)
			})
			got := err.Error()
			if !strings.Contains(got, tc.wantText) {
				t.Errorf("render error does not mention %q:\n%s", tc.wantText, got)
			}
			if !strings.Contains(got, "faultDaemon.latencyDelay") {
				t.Errorf("render error does not name the field that is wrong:\n%s", got)
			}
		})
	}
}

// TestLoadEmbeddedChart_OrdersProbeTimingsRenderFromValues covers the move
// itself. The figures are today's, with one deliberate change:
// failureThreshold is now explicit on the readiness probe, where it was
// Kubernetes' own default -- the same softening of "byte-for-byte" to
// "semantically identical" that the other three services' probe move made.
//
// The 125s liveness initialDelaySeconds is asserted by value on purpose: it
// is sized past orders' four-step, 30s-each startup retry chain (up to 120s
// worst case), and a future author trimming it to match its siblings' 65s
// would reintroduce the epic-2 Finding A race.
func TestLoadEmbeddedChart_OrdersProbeTimingsRenderFromValues(t *testing.T) {
	readiness, liveness := probeTimings(t, renderChart(t), "orders")
	if want := (probeTiming{2, 5, 3}); readiness != want {
		t.Errorf("orders readinessProbe = %+v, want %+v", readiness, want)
	}
	if want := (probeTiming{125, 10, 3}); liveness != want {
		t.Errorf("orders livenessProbe = %+v, want %+v -- 125s is sized past orders' own startup retry chain, not a default to be trimmed", liveness, want)
	}

	// And the fields really come from values rather than having been left
	// as literals: an override has to reach the manifest.
	overridden := renderChartWithValues(t, func(vals map[string]any) {
		b := probeBlockValues(t, vals, "orders", "liveness")
		b["initialDelaySeconds"] = 130
		b["periodSeconds"] = 11
		b["failureThreshold"] = 4
	})
	_, livenessAfter := probeTimings(t, overridden, "orders")
	if want := (probeTiming{130, 11, 4}); livenessAfter != want {
		t.Errorf("orders livenessProbe = %+v after overriding its values, want %+v -- the fields are still literals in the template", livenessAfter, want)
	}
}

// TestLoadEmbeddedChart_FaultProbeBlockFailures is the named-failure half
// of the matrix. Before orders-deployment.yaml included the check itself,
// `orders.probes` overridden away produced a raw Helm nil-pointer error
// naming an expression -- which Helm reports from whichever template
// rendered first, a long way from the cause.
func TestLoadEmbeddedChart_FaultProbeBlockFailures(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(t *testing.T, vals map[string]any)
		wantText string
	}{
		{
			name: "the whole block overridden away",
			mutate: func(t *testing.T, vals map[string]any) {
				delete(warmupServiceValues(t, vals, "orders"), "probes")
			},
			wantText: "orders.probes is not set",
		},
		{
			name: "a scalar instead of a mapping",
			mutate: func(t *testing.T, vals map[string]any) {
				warmupServiceValues(t, vals, "orders")["probes"] = "whatever"
			},
			wantText: "not a mapping of `readiness` and `liveness`",
		},
		{
			name: "one probe dropped",
			mutate: func(t *testing.T, vals map[string]any) {
				delete(probeValues(t, vals, "orders"), "readiness")
			},
			wantText: "has no `readiness` block",
		},
		{
			name: "a probe that is a scalar",
			mutate: func(t *testing.T, vals map[string]any) {
				probeValues(t, vals, "orders")["liveness"] = 3
			},
			wantText: "orders.probes.liveness is a",
		},
		// The four rows below are the ONLY coverage of
		// cloudbench.probe.int for orders, and orders is the only service
		// no other guard checks -- cloudbench.warmup.validateProbes runs
		// for the three dialled services and never sees it. Every
		// field-level case in chart_test.go mutates catalog, which the
		// warm-up guard already covers, so without these four, deleting
		// the probe.int includes from cloudbench.fault.validateProbes
		// leaves the whole package green.
		{
			name: "a quoted field",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "orders", "readiness")["periodSeconds"] = "five"
			},
			wantText: "orders.probes.readiness.periodSeconds = five is a string",
		},
		{
			name: "a field dropped",
			mutate: func(t *testing.T, vals map[string]any) {
				delete(probeBlockValues(t, vals, "orders", "liveness"), "failureThreshold")
			},
			wantText: "orders.probes.liveness.failureThreshold is not set",
		},
		{
			name: "a field below its minimum",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "orders", "liveness")["periodSeconds"] = 0
			},
			wantText: "is below its minimum of 1",
		},
		{
			name: "a fractional field",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "orders", "readiness")["initialDelaySeconds"] = 2.5
			},
			wantText: "is not a whole number",
		},
		{
			// timeoutSeconds specifically: it is the field this guard's
			// bound is measured against and the one an author is most
			// likely to try to add, so the refusal has to send them to the
			// template that explains why it is not read from the chart.
			name: "an unknown key",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "orders", "readiness")["timeoutSeconds"] = 3
			},
			wantText: `has an unknown key "timeoutSeconds"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				tc.mutate(t, vals)
			})
			got := err.Error()
			if !strings.Contains(got, tc.wantText) {
				t.Errorf("render error does not mention %q:\n%s", tc.wantText, got)
			}
			if strings.Contains(got, "nil pointer evaluating") {
				t.Errorf("render failed with a raw Helm nil-pointer error instead of a named one:\n%s", got)
			}
		})
	}
}

// TestLoadEmbeddedChart_FaultGuardCoversEveryFaultableService pins the
// service list against the control-plane's own authority. `orders` is the
// row that matters: it carries no warm-up dial, so
// cloudbench.warmup.services excludes it, and a guard that reused that list
// would cover three faultable services out of four.
func TestLoadEmbeddedChart_FaultGuardCoversEveryFaultableService(t *testing.T) {
	for _, service := range []string{"frontend", "catalog", "checkout", "orders"} {
		t.Run(service, func(t *testing.T) {
			if !IsScalableService(service) {
				t.Fatalf("%q is not one of the domain services a fault can target", service)
			}
			err := renderChartExpectingError(t, func(vals map[string]any) {
				delete(warmupServiceValues(t, vals, service), "probes")
			})
			if got := err.Error(); !strings.Contains(got, service+".probes") {
				t.Errorf("dropping %s.probes did not produce a named failure about it:\n%s", service, got)
			}
		})
	}
}
