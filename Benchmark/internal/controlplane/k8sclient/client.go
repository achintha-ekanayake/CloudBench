package k8sclient

import (
	"fmt"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
)

// LoadConfig builds a Kubernetes REST config using client-go's standard
// kubeconfig loading rules: the KUBECONFIG environment variable, falling
// back to ~/.kube/config, optionally overridden by an explicit path (e.g.
// from a CLI flag). No new configuration mechanism is introduced.
func LoadConfig(explicitPath string) (*rest.Config, error) {
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	if explicitPath != "" {
		loadingRules.ExplicitPath = explicitPath
	}

	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		loadingRules,
		&clientcmd.ConfigOverrides{},
	).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig: %w", err)
	}
	return cfg, nil
}

// NewClient builds a Kubernetes clientset from a REST config.
func NewClient(cfg *rest.Config) (kubernetes.Interface, error) {
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("build kubernetes client: %w", err)
	}
	return client, nil
}

// NewMetricsClient builds a metrics-server (metrics.k8s.io) clientset from
// the same *rest.Config LoadConfig produces, mirroring NewClient's own
// shape -- get_resource_usage (Story 4.3) is the first caller to need one.
// It deliberately takes the already-built *rest.Config rather than a
// kubeconfig path: callers building both this and the ordinary Kubernetes
// clientset (k8sclient.GetResourceUsage, cmd/control-plane/main.go's
// runServeWith) share exactly one LoadConfig call, never loading the
// kubeconfig twice just to build two clients from it.
func NewMetricsClient(cfg *rest.Config) (metricsclientset.Interface, error) {
	client, err := metricsclientset.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("build metrics client: %w", err)
	}
	return client, nil
}
