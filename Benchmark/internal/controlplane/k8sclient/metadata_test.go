package k8sclient

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func metadataConfigMapFixture(rawYAML string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: metadataConfigMapName, Namespace: Namespace},
		Data:       map[string]string{metadataConfigMapKey: rawYAML},
	}
}

const validMetadataYAML = `
services:
  - name: frontend
    slo: {latency_p99_ms: 200, error_rate_max: 0.01}
    resources: {cpu_millicores: 250, memory_mib: 128}
  - name: postgres-catalog
    kind: datastore
dependencies:
  - {from: frontend, to: postgres-catalog, kind: db}
`

// TestLoadMetadata_HappyPath covers the AC1 read path: the ConfigMap
// exists and its embedded metadata.yaml parses, so LoadMetadata returns
// the full parsed document -- services (with nested slo/resources) and
// dependencies -- verbatim, nothing trimmed or recomputed (AD-16).
func TestLoadMetadata_HappyPath(t *testing.T) {
	client := fake.NewSimpleClientset(metadataConfigMapFixture(validMetadataYAML))

	got, err := LoadMetadata(context.Background(), client, Namespace)
	if err != nil {
		t.Fatalf("LoadMetadata() error = %v, want nil", err)
	}

	if len(got.Services) != 2 {
		t.Fatalf("Services = %+v, want 2 entries", got.Services)
	}
	frontend := got.Services[0]
	if frontend.Name != "frontend" {
		t.Fatalf("Services[0].Name = %q, want %q", frontend.Name, "frontend")
	}
	if frontend.SLO == nil || frontend.SLO.LatencyP99Ms != 200 || frontend.SLO.ErrorRateMax != 0.01 {
		t.Fatalf("Services[0].SLO = %+v, want {200 0.01}", frontend.SLO)
	}
	if frontend.Resources == nil || frontend.Resources.CPUMillicores != 250 || frontend.Resources.MemoryMiB != 128 {
		t.Fatalf("Services[0].Resources = %+v, want {250 128}", frontend.Resources)
	}

	datastore := got.Services[1]
	if datastore.Name != "postgres-catalog" || datastore.Kind != "datastore" {
		t.Fatalf("Services[1] = %+v, want name=postgres-catalog kind=datastore", datastore)
	}
	if datastore.SLO != nil || datastore.Resources != nil {
		t.Fatalf("Services[1] SLO/Resources = %+v/%+v, want both nil (datastore)", datastore.SLO, datastore.Resources)
	}

	if len(got.Dependencies) != 1 {
		t.Fatalf("Dependencies = %+v, want 1 entry", got.Dependencies)
	}
	dep := got.Dependencies[0]
	if dep.From != "frontend" || dep.To != "postgres-catalog" || dep.Kind != "db" {
		t.Fatalf("Dependencies[0] = %+v, want {frontend postgres-catalog db}", dep)
	}
}

// TestLoadMetadata_ConfigMapMissing covers the I/O matrix's "ConfigMap
// missing at startup" row: LoadMetadata returns an error (which runServe
// then treats as a fail-fast startup failure), not a zero-value success.
func TestLoadMetadata_ConfigMapMissing(t *testing.T) {
	client := fake.NewSimpleClientset() // nothing installed

	_, err := LoadMetadata(context.Background(), client, Namespace)
	if err == nil {
		t.Fatal("LoadMetadata() error = nil, want an error when the ConfigMap does not exist")
	}
}

// TestLoadMetadata_MissingDataKey covers a ConfigMap that exists but
// carries none of the expected "metadata.yaml" data key -- a malformed
// chart install, distinct from unparsable YAML.
func TestLoadMetadata_MissingDataKey(t *testing.T) {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: metadataConfigMapName, Namespace: Namespace},
		Data:       map[string]string{"some-other-key": "value"},
	}
	client := fake.NewSimpleClientset(cm)

	_, err := LoadMetadata(context.Background(), client, Namespace)
	if err == nil {
		t.Fatal("LoadMetadata() error = nil, want an error when the configmap has no metadata.yaml key")
	}
	if !strings.Contains(err.Error(), "metadata.yaml") {
		t.Fatalf("error = %q, want it to name the missing metadata.yaml key", err.Error())
	}
}

// TestLoadMetadata_MalformedYAML covers the I/O matrix's "ConfigMap
// content isn't valid YAML at startup" row.
func TestLoadMetadata_MalformedYAML(t *testing.T) {
	client := fake.NewSimpleClientset(metadataConfigMapFixture("services: [this is not: valid: yaml"))

	_, err := LoadMetadata(context.Background(), client, Namespace)
	if err == nil {
		t.Fatal("LoadMetadata() error = nil, want an error for malformed YAML")
	}
}
