package k8sclient

import (
	"reflect"
	"strings"
	"testing"

	"helm.sh/helm/v4/pkg/chart/common"
	chartutil "helm.sh/helm/v4/pkg/chart/common/util"
	"helm.sh/helm/v4/pkg/engine"
	"sigs.k8s.io/yaml"
)

// renderChart loads and templates the embedded cloudbench-benchmark chart
// with its own default values, returning the rendered template files
// keyed by their full ("<chart>/templates/<file>.yaml") name. Shared by
// every test below so each one only asserts, rather than re-deriving how
// to render.
func renderChart(t *testing.T) map[string]string {
	t.Helper()

	chrt, err := loadEmbeddedChart()
	if err != nil {
		t.Fatalf("loadEmbeddedChart() error = %v, want nil", err)
	}
	if chrt.Metadata == nil || chrt.Metadata.Name != "cloudbench-benchmark" {
		t.Fatalf("chart metadata = %+v, want name %q", chrt.Metadata, "cloudbench-benchmark")
	}

	renderValues, err := chartutil.ToRenderValues(chrt, chrt.Values, common.ReleaseOptions{
		Name:      ReleaseName,
		Namespace: Namespace,
		IsInstall: true,
	}, nil)
	if err != nil {
		t.Fatalf("ToRenderValues() error = %v, want nil", err)
	}

	rendered, err := engine.Render(chrt, renderValues)
	if err != nil {
		t.Fatalf("engine.Render() error = %v, want nil", err)
	}
	return rendered
}

// findRenderedFile returns the content of the one rendered file whose name
// ends in suffix, failing the test if there isn't exactly one match.
func findRenderedFile(t *testing.T, rendered map[string]string, suffix string) string {
	t.Helper()

	var match string
	found := 0
	for name, content := range rendered {
		if strings.HasSuffix(name, suffix) {
			match = content
			found++
		}
	}
	if found != 1 {
		t.Fatalf("expected exactly one rendered file ending in %q, found %d; files: %v", suffix, found, keysOf(rendered))
	}
	return match
}

// TestLoadEmbeddedChart_RendersWithoutError verifies the embedded
// cloudbench-benchmark chart (deploy/helm/cloudbench-benchmark/) parses and
// templates cleanly -- a YAML/templating error here would otherwise only
// surface against a live cluster, which this environment doesn't have (see
// the spec's Design Notes). It does not apply anything: rendering is a
// pure function over the chart + values.
func TestLoadEmbeddedChart_RendersWithoutError(t *testing.T) {
	rendered := renderChart(t)

	wantFiles := []string{
		"control-plane-deployment.yaml",
		"control-plane-service.yaml",
		"frontend-deployment.yaml",
		"frontend-service.yaml",
	}
	for _, want := range wantFiles {
		content := findRenderedFile(t, rendered, want)
		if strings.TrimSpace(content) == "" {
			t.Errorf("rendered %q is empty", want)
		}
	}

	// AD-20: literal Service names, no fullname/release-name prefixing.
	if content := findRenderedFile(t, rendered, "control-plane-service.yaml"); !strings.Contains(content, "name: control-plane\n") {
		t.Errorf("control-plane Service manifest does not pin the literal name %q:\n%s", "control-plane", content)
	}
	if content := findRenderedFile(t, rendered, "frontend-service.yaml"); !strings.Contains(content, "name: frontend\n") {
		t.Errorf("frontend Service manifest does not pin the literal name %q:\n%s", "frontend", content)
	}
}

// deploymentContainerArgs is the minimal shape needed to pull
// spec.template.spec.containers[0].args out of a rendered Deployment
// manifest.
type deploymentContainerArgs struct {
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Args []string `json:"args"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

// TestLoadEmbeddedChart_DeploymentArgs guards the exact bug this story
// exists to prevent: control-plane's Deployment must launch the binary
// with "serve" (a stub/missing "serve" argument would crash-loop the pod,
// since runServe is the only thing that makes it a long-running server
// rather than the one-shot lifecycle CLI). TestLoadEmbeddedChart_
// RendersWithoutError above would still pass even if "serve" were dropped
// from control-plane-deployment.yaml's args, since it never inspects
// container args -- this test closes that gap.
func TestLoadEmbeddedChart_DeploymentArgs(t *testing.T) {
	rendered := renderChart(t)

	cases := []struct {
		fileSuffix string
		wantArgs   []string
	}{
		{"control-plane-deployment.yaml", []string{"serve", "--addr", ":8080"}},
		{"frontend-deployment.yaml", []string{"--addr", ":8080"}},
	}

	for _, tc := range cases {
		content := findRenderedFile(t, rendered, tc.fileSuffix)

		var dep deploymentContainerArgs
		if err := yaml.Unmarshal([]byte(content), &dep); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.fileSuffix, err)
		}
		if len(dep.Spec.Template.Spec.Containers) != 1 {
			t.Fatalf("%s: containers = %d, want 1", tc.fileSuffix, len(dep.Spec.Template.Spec.Containers))
		}

		gotArgs := dep.Spec.Template.Spec.Containers[0].Args
		if !reflect.DeepEqual(gotArgs, tc.wantArgs) {
			t.Errorf("%s: container args = %v, want %v", tc.fileSuffix, gotArgs, tc.wantArgs)
		}
	}
}

func keysOf(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
