package k8sclient

// Chart-render tests for templates/hpa.yaml -- the Horizontal Pod Autoscaler
// the domain services can be given as experiment apparatus.
//
// A separate file from chart_test.go deliberately: that file is past 3500
// lines and the epic-8 retrospective's action item 66 already asks for it to
// be split, so new chart coverage starts outside it rather than adding to the
// problem. The shared render helpers (renderChart, renderChartWithValues,
// renderChartExpectingError) live in chart_test.go and are used from here --
// same package, so nothing is duplicated.
//
// What these tests are protecting, in order of how quietly it would break:
//
//  1. "Off by default, and off means off." The epic's standing constraint. A
//     template that renders a stray document, or even a stray `---`, with the
//     shipped values breaks the promise that adding it changed nothing.
//  2. The CPU-request guard. An HPA on CPU utilisation with no CPU request on
//     the target reports <unknown> and never scales -- which is visually
//     indistinguishable from an autoscaler that correctly decided to do
//     nothing. That is the single most expensive silent failure available
//     here, because it would produce a flat replica count that reads as a
//     legitimate measurement.
//  3. Every bound being a stated figure. Nothing in this chart invents a
//     number a run is read against (the warm-up dial's rule, applied here).

import (
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// hpaTemplateKey is the rendered-map key for the HPA template, in the same
// "<chart>/templates/<file>" form renderChart returns for every other file.
const hpaTemplateKey = "cloudbench-benchmark/templates/hpa.yaml"

// renderedHPA is the subset of a HorizontalPodAutoscaler these tests assert
// on. Deliberately not the typed autoscaling/v2 struct: a hand-written subset
// fails loudly when a field it names disappears from the template, whereas
// unmarshalling into the API type would silently zero it.
type renderedHPA struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name      string            `json:"name"`
		Namespace string            `json:"namespace"`
		Labels    map[string]string `json:"labels"`
	} `json:"metadata"`
	Spec struct {
		ScaleTargetRef struct {
			APIVersion string `json:"apiVersion"`
			Kind       string `json:"kind"`
			Name       string `json:"name"`
		} `json:"scaleTargetRef"`
		MinReplicas int `json:"minReplicas"`
		MaxReplicas int `json:"maxReplicas"`
		Metrics     []struct {
			Type     string `json:"type"`
			Resource struct {
				Name   string `json:"name"`
				Target struct {
					Type               string `json:"type"`
					AverageUtilization int    `json:"averageUtilization"`
				} `json:"target"`
			} `json:"resource"`
		} `json:"metrics"`
		Behavior map[string]any `json:"behavior"`
	} `json:"spec"`
}

// enableHPA returns a mutate func turning the dial on for one service with a
// complete, valid configuration, so each negative test below can break
// exactly one field and nothing else.
func enableHPA(service string, edit func(hpa map[string]any)) func(vals map[string]any) {
	return func(vals map[string]any) {
		hpa := map[string]any{
			"enabled":                        true,
			"services":                       []any{service},
			"minReplicas":                    1,
			"maxReplicas":                    6,
			"targetCPUUtilizationPercentage": 50,
			"behavior":                       map[string]any{},
		}
		if edit != nil {
			edit(hpa)
		}
		vals["autoscaling"] = map[string]any{"hpa": hpa}
	}
}

// TestLoadEmbeddedChart_DefaultValuesRenderNoHPA pins the epic's standing
// "everything new defaults off" constraint at its strictest reading: with the
// shipped values the template contributes no document at all, not an empty
// one and not a bare separator.
func TestLoadEmbeddedChart_DefaultValuesRenderNoHPA(t *testing.T) {
	rendered := renderChart(t)

	out, ok := rendered[hpaTemplateKey]
	if !ok {
		// The engine may drop a file that renders to nothing; that is the
		// desired outcome too, so absence is a pass.
		return
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("%s with default values rendered %d bytes, want nothing:\n%s",
			hpaTemplateKey, len(out), out)
	}
	if strings.Contains(out, "HorizontalPodAutoscaler") {
		t.Errorf("%s with default values rendered an HPA; the dial must default off", hpaTemplateKey)
	}
}

// TestLoadEmbeddedChart_HPARendersForConfiguredService asserts the whole
// rendered object, not just that something appeared: the control law
// (averageUtilization), the bounds, and the target reference are each the
// configured figure, because a template that renders a syntactically valid
// HPA pointed at the wrong Deployment would pass a mere presence check.
func TestLoadEmbeddedChart_HPARendersForConfiguredService(t *testing.T) {
	rendered := renderChartWithValues(t, enableHPA("catalog", nil))

	out := rendered[hpaTemplateKey]
	var got renderedHPA
	if err := yaml.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal rendered HPA: %v\nrendered:\n%s", err, out)
	}

	if got.Kind != "HorizontalPodAutoscaler" {
		t.Errorf("kind = %q, want HorizontalPodAutoscaler", got.Kind)
	}
	// autoscaling/v2 specifically: v1 cannot express `behavior`, and without
	// it scale-down stabilisation is an invisible 300s default that dominates
	// any run shorter than a few minutes.
	if got.APIVersion != "autoscaling/v2" {
		t.Errorf("apiVersion = %q, want autoscaling/v2", got.APIVersion)
	}
	if got.Metadata.Name != "catalog" {
		t.Errorf("metadata.name = %q, want catalog (literal name, AD-20)", got.Metadata.Name)
	}
	if got.Metadata.Namespace != Namespace {
		t.Errorf("metadata.namespace = %q, want %q", got.Metadata.Namespace, Namespace)
	}
	if got := got.Metadata.Labels["cloudbench.io/role"]; got != "experiment-apparatus" {
		t.Errorf("cloudbench.io/role = %q, want experiment-apparatus -- the label is how a teardown or audit tells apparatus from the benchmark proper", got)
	}
	if got.Spec.ScaleTargetRef.Kind != "Deployment" || got.Spec.ScaleTargetRef.Name != "catalog" {
		t.Errorf("scaleTargetRef = %+v, want Deployment/catalog", got.Spec.ScaleTargetRef)
	}
	if got.Spec.MinReplicas != 1 || got.Spec.MaxReplicas != 6 {
		t.Errorf("replica bounds = [%d,%d], want [1,6]", got.Spec.MinReplicas, got.Spec.MaxReplicas)
	}
	if len(got.Spec.Metrics) != 1 {
		t.Fatalf("len(metrics) = %d, want 1", len(got.Spec.Metrics))
	}
	m := got.Spec.Metrics[0]
	if m.Type != "Resource" || m.Resource.Name != "cpu" {
		t.Errorf("metric = %s/%s, want Resource/cpu", m.Type, m.Resource.Name)
	}
	if m.Resource.Target.Type != "Utilization" || m.Resource.Target.AverageUtilization != 50 {
		t.Errorf("target = %s/%d, want Utilization/50", m.Resource.Target.Type, m.Resource.Target.AverageUtilization)
	}
}

// TestLoadEmbeddedChart_HPAOmitsBehaviorWhenUnset is the counterpart to the
// passthrough test below. An empty `behavior: {}` rendered into the object is
// not the same as omitting it -- Kubernetes applies its own documented
// defaults only when the field is absent -- so an empty map must produce no
// key rather than an empty one.
func TestLoadEmbeddedChart_HPAOmitsBehaviorWhenUnset(t *testing.T) {
	rendered := renderChartWithValues(t, enableHPA("catalog", nil))

	out := rendered[hpaTemplateKey]
	if strings.Contains(out, "behavior:") {
		t.Errorf("rendered HPA carries a `behavior:` key with behavior unset; it must be omitted so Kubernetes' own defaults apply:\n%s", out)
	}

	var got renderedHPA
	if err := yaml.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal rendered HPA: %v", err)
	}
	if got.Spec.Behavior != nil {
		t.Errorf("spec.behavior = %v, want absent", got.Spec.Behavior)
	}
}

// TestLoadEmbeddedChart_HPAPassesBehaviorThrough covers the knob that matters
// most for a short run: with scale-down stabilisation left at Kubernetes'
// 300s default, a run of a few minutes never scales back down at all, so the
// run measures the window rather than the autoscaler.
func TestLoadEmbeddedChart_HPAPassesBehaviorThrough(t *testing.T) {
	rendered := renderChartWithValues(t, enableHPA("catalog", func(hpa map[string]any) {
		hpa["behavior"] = map[string]any{
			"scaleDown": map[string]any{"stabilizationWindowSeconds": 0},
			"scaleUp":   map[string]any{"stabilizationWindowSeconds": 15},
		}
	}))

	var got renderedHPA
	if err := yaml.Unmarshal([]byte(rendered[hpaTemplateKey]), &got); err != nil {
		t.Fatalf("unmarshal rendered HPA: %v", err)
	}
	down, ok := got.Spec.Behavior["scaleDown"].(map[string]any)
	if !ok {
		t.Fatalf("spec.behavior.scaleDown missing or wrong shape: %#v", got.Spec.Behavior)
	}
	if w := down["stabilizationWindowSeconds"]; w != float64(0) {
		t.Errorf("scaleDown.stabilizationWindowSeconds = %v (%T), want 0", w, w)
	}
}

// TestLoadEmbeddedChart_HPARendersOnePerConfiguredService guards the ranging:
// one template file covers all four domain services, so the loop emitting a
// single object for a multi-service list, or the same name twice, is the
// failure mode a per-service file would not have had.
func TestLoadEmbeddedChart_HPARendersOnePerConfiguredService(t *testing.T) {
	rendered := renderChartWithValues(t, func(vals map[string]any) {
		vals["autoscaling"] = map[string]any{"hpa": map[string]any{
			"enabled":                        true,
			"services":                       []any{"catalog", "orders", "frontend"},
			"minReplicas":                    2,
			"maxReplicas":                    8,
			"targetCPUUtilizationPercentage": 70,
			"behavior":                       map[string]any{},
		}}
	})

	out := rendered[hpaTemplateKey]
	if n := strings.Count(out, "kind: HorizontalPodAutoscaler"); n != 3 {
		t.Errorf("rendered %d HPAs for 3 configured services, want 3:\n%s", n, out)
	}
	for _, svc := range []string{"catalog", "orders", "frontend"} {
		if !strings.Contains(out, "name: "+svc) {
			t.Errorf("rendered HPAs do not target %q", svc)
		}
	}
	// checkout was not configured, so it must not appear.
	if strings.Contains(out, "name: checkout") {
		t.Error("rendered an HPA for checkout, which was not in services")
	}
}

// TestLoadEmbeddedChart_HPARefusesServiceWithoutCPURequest is the important
// one. HPA CPU utilisation is a percentage OF THE REQUEST; with no request
// the metrics API returns no utilisation, the HPA reports <unknown>, and it
// never scales -- producing a flat replica count that looks exactly like a
// correct decision to hold steady. Story 8.2 put a request on every domain
// service for this reason, so the guard exists to catch a values override
// that removes one.
func TestLoadEmbeddedChart_HPARefusesServiceWithoutCPURequest(t *testing.T) {
	err := renderChartExpectingError(t, func(vals map[string]any) {
		enableHPA("catalog", nil)(vals)
		catalog, ok := vals["catalog"].(map[string]any)
		if !ok {
			t.Fatalf("values.catalog is %T, want a map", vals["catalog"])
		}
		resources, ok := catalog["resources"].(map[string]any)
		if !ok {
			t.Fatalf("values.catalog.resources is %T, want a map", catalog["resources"])
		}
		requests, ok := resources["requests"].(map[string]any)
		if !ok {
			t.Fatalf("values.catalog.resources.requests is %T, want a map", resources["requests"])
		}
		delete(requests, "cpu")
	})

	for _, want := range []string{"resources.requests.cpu", "<unknown>"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("render error = %q, want it to mention %q so the cause is readable at the failure", err, want)
		}
	}
}

// TestLoadEmbeddedChart_HPARefusesUnstatedOrOutOfRangeFigures covers every
// numeric and membership guard in one table. Each case breaks exactly one
// field of an otherwise valid configuration, which is what distinguishes "the
// guard fired" from "the render was broken anyway".
func TestLoadEmbeddedChart_HPARefusesUnstatedOrOutOfRangeFigures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		edit     func(hpa map[string]any)
		wantText string
	}{
		{
			name:     "no services while enabled",
			edit:     func(hpa map[string]any) { hpa["services"] = []any{} },
			wantText: "is empty",
		},
		{
			name:     "infrastructure service",
			edit:     func(hpa map[string]any) { hpa["services"] = []any{"prometheus"} },
			wantText: "not one of this chart's four scalable domain services",
		},
		{
			name:     "services as a bare string",
			edit:     func(hpa map[string]any) { hpa["services"] = "catalog" },
			wantText: "not a list",
		},
		{
			name:     "maxReplicas unset",
			edit:     func(hpa map[string]any) { delete(hpa, "maxReplicas") },
			wantText: "autoscaling.hpa.maxReplicas is not set",
		},
		{
			name:     "target unset",
			edit:     func(hpa map[string]any) { delete(hpa, "targetCPUUtilizationPercentage") },
			wantText: "autoscaling.hpa.targetCPUUtilizationPercentage is not set",
		},
		{
			name:     "target above 100",
			edit:     func(hpa map[string]any) { hpa["targetCPUUtilizationPercentage"] = 150 },
			wantText: "outside 1-100",
		},
		{
			name:     "target zero",
			edit:     func(hpa map[string]any) { hpa["targetCPUUtilizationPercentage"] = 0 },
			wantText: "outside 1-100",
		},
		{
			name:     "fractional target",
			edit:     func(hpa map[string]any) { hpa["targetCPUUtilizationPercentage"] = 50.5 },
			wantText: "not a whole number",
		},
		{
			name:     "maxReplicas below minReplicas",
			edit:     func(hpa map[string]any) { hpa["minReplicas"] = 4; hpa["maxReplicas"] = 2 },
			wantText: "is below autoscaling.hpa.minReplicas",
		},
		{
			name:     "minReplicas zero",
			edit:     func(hpa map[string]any) { hpa["minReplicas"] = 0 },
			wantText: "below 1",
		},
		{
			name:     "maxReplicas as a string",
			edit:     func(hpa map[string]any) { hpa["maxReplicas"] = "6" },
			wantText: "not a whole number",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, enableHPA("catalog", tc.edit))
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("render error = %q, want it to contain %q", err, tc.wantText)
			}
		})
	}
}
