package k8sclient

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"
)

// metadataConfigMapName is the literal name of the ConfigMap Story 3.1's
// Helm chart ships (deploy/helm/cloudbench-benchmark/templates/
// metadata-configmap.yaml) -- the same "cloudbench-metadata" name
// chart_test.go's TestLoadEmbeddedChart_MetadataConfigMap already asserts
// on.
const metadataConfigMapName = "cloudbench-metadata"

// metadataConfigMapKey is the single data key the ConfigMap carries its
// embedded metadata.yaml content under (metadata-configmap.yaml's own
// `.Files.Get "files/metadata.yaml"`).
const metadataConfigMapKey = "metadata.yaml"

// ServiceEntry is one node in Metadata's flat services list: either a
// domain service (SLO/Resources populated) or a datastore (Kind
// "datastore", SLO/Resources both nil) -- AD-12's schema, mirrored here
// verbatim as the production type (chart_test.go's metadataDoc is the
// test-only equivalent it was validated against in Story 3.1).
type ServiceEntry struct {
	Name      string     `json:"name"`
	Kind      string     `json:"kind,omitempty"`
	SLO       *SLO       `json:"slo,omitempty"`
	Resources *Resources `json:"resources,omitempty"`
}

// SLO is a domain service's declared latency/error-rate target.
type SLO struct {
	LatencyP99Ms float64 `json:"latency_p99_ms"`
	ErrorRateMax float64 `json:"error_rate_max"`
}

// Resources is a domain service's declared resource footprint.
type Resources struct {
	CPUMillicores int `json:"cpu_millicores"`
	MemoryMiB     int `json:"memory_mib"`
}

// DependencyEdge is one edge in Metadata's flat dependencies list: From/To
// name services[].name entries, Kind is one of sync/async/db/cache
// (AD-12).
type DependencyEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

// Metadata is AD-12's full schema: the declared service list plus its
// dependency topology, unmarshaled verbatim from the ConfigMap's embedded
// metadata.yaml -- nothing trimmed, nothing recomputed (AD-16). JSON field
// names mirror the YAML schema's own names, not Go/JSON convention, so the
// HTTP response matches "exactly as authored" (spec Intent).
type Metadata struct {
	Services     []ServiceEntry   `json:"services"`
	Dependencies []DependencyEdge `json:"dependencies"`
}

// LoadMetadata reads the "cloudbench-metadata" ConfigMap (Story 3.1) and
// unmarshals its embedded metadata.yaml content into Metadata. Per AD-12,
// this is called exactly once, at `serve` startup (cmd/control-plane/
// main.go's runServe) -- never per-request and never on a timer/watch. It
// takes the Kubernetes client as an interface (mirrors ScaleWith/
// StatusWith) so it's testable against a fake clientset, without a live or
// configured cluster.
//
// Unlike Postgres/NATS/Redis's startup dependencies (which have a real
// pod-scheduling race with the services that depend on them), the Metadata
// ConfigMap is chart-installed statically and exists as soon as the Helm
// release exists -- there is no timing race to retry through, so this
// makes a single Get call and returns its error as-is on failure (missing
// ConfigMap, malformed YAML): both are real configuration errors worth
// failing `serve`'s startup on, not transient conditions worth retrying
// (spec Design Notes).
func LoadMetadata(ctx context.Context, client kubernetes.Interface, namespace string) (Metadata, error) {
	cm, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, metadataConfigMapName, metav1.GetOptions{})
	if err != nil {
		return Metadata{}, fmt.Errorf("load metadata: get configmap %q: %w", metadataConfigMapName, err)
	}

	raw, ok := cm.Data[metadataConfigMapKey]
	if !ok {
		return Metadata{}, fmt.Errorf("load metadata: configmap %q has no %q key", metadataConfigMapName, metadataConfigMapKey)
	}

	var metadata Metadata
	if err := yaml.Unmarshal([]byte(raw), &metadata); err != nil {
		return Metadata{}, fmt.Errorf("load metadata: unmarshal %q: %w", metadataConfigMapKey, err)
	}
	// An empty/whitespace/comment-only value unmarshals to a zero-value
	// Metadata{} without error -- that would otherwise let serve start
	// "successfully" and /api/metadata silently return
	// {"services":null,"dependencies":null} for what is actually a broken
	// chart install, contradicting the spec's own "fails to start entirely
	// rather than serving a broken/partial endpoint" intent. Checked on the
	// parsed result (not just raw's emptiness) so it also catches valid-YAML
	// documents that simply never declare a services list.
	if len(metadata.Services) == 0 {
		return Metadata{}, fmt.Errorf("load metadata: %q has no services declared", metadataConfigMapKey)
	}

	return metadata, nil
}
