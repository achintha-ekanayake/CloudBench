package k8sclient

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
)

// resourceUsageQueryTimeout bounds the total time GetResourceUsageWith
// spends across both its Deployment Get and PodMetricses List calls
// (mirrors metricsquery.go's queryTimeout and api/status.go's
// statusTimeout) -- a hung apiserver/metrics-server must not stall a
// get_resource_usage() request indefinitely.
const resourceUsageQueryTimeout = 5 * time.Second

// ResourceUsage is get_resource_usage(service_id)'s result (Story 4.3):
// CPU/memory usage summed across every pod currently backing service, plus
// its Deployment's own desired/ready replica counts. Units mirror
// Metadata's own Resources struct (metadata.go, AD-17): CPU in millicores,
// memory in MiB -- never a raw resource.Quantity. JSON field names are
// snake_case to match Resources' own "cpu_millicores"/"memory_mib" tags,
// not Go/JSON convention.
type ResourceUsage struct {
	CPUMillicores   int64 `json:"cpu_millicores"`
	MemoryMiB       int64 `json:"memory_mib"`
	ReplicasDesired int32 `json:"replicas_desired"`
	ReplicasReady   int32 `json:"replicas_ready"`
}

// resourceUsageLabelSelector builds the app.kubernetes.io/name=<service>
// selector every domain-service Deployment's pod template already carries
// (see e.g. catalog-deployment.yaml) -- the same label scale()'s target
// Deployment (scale.go) selects its own pods through, so CPU/memory here
// are summed across every pod currently backing service regardless of how
// many replicas scale() has set (the spec's "never one hardcoded pod"
// constraint).
func resourceUsageLabelSelector(service string) string {
	return "app.kubernetes.io/name=" + service
}

// GetResourceUsage runs get_resource_usage(service_id) end-to-end against
// a real cluster: it loads the kubeconfig exactly once and builds both the
// ordinary Kubernetes clientset and the metrics-server clientset from that
// single *rest.Config (LoadConfig -> NewClient/NewMetricsClient, never
// reloading the kubeconfig a second time just for the metrics client),
// then delegates the actual query logic to GetResourceUsageWith.
func GetResourceUsage(ctx context.Context, kubeconfigPath, service string) (ResourceUsage, error) {
	cfg, err := LoadConfig(kubeconfigPath)
	if err != nil {
		return ResourceUsage{}, NewResourceUsageQueryError(err.Error())
	}
	client, err := NewClient(cfg)
	if err != nil {
		return ResourceUsage{}, NewResourceUsageQueryError(err.Error())
	}
	metricsClient, err := NewMetricsClient(cfg)
	if err != nil {
		return ResourceUsage{}, NewResourceUsageQueryError(err.Error())
	}
	return GetResourceUsageWith(ctx, client, metricsClient, service)
}

// GetResourceUsageWith implements get_resource_usage(service_id)'s query
// logic: service's own Deployment for replicas_desired (.spec.replicas,
// nil -> 1, matching status.go's componentStatuses) and replicas_ready
// (.status.readyReplicas), plus metrics-server's PodMetricses for CPU/
// memory, summed across every pod matching
// app.kubernetes.io/name=<service> -- never one hardcoded pod, since
// scale() can make this N. A Deployment that can't be found, or a
// metrics-server query that itself fails, both surface as the same
// NewResourceUsageQueryError 502 -- covering "cluster drift" (a valid
// domain service whose live Deployment is missing) and "metrics-server
// unreachable" from one constructor, per the spec's Always/errors.go
// notes. The 404 "not a domain service" case never reaches this function
// at all: that check is api/resource_usage.go's job, before
// GetResourceUsageWith is ever called.
//
// A metrics-server lookup that succeeds but returns zero samples (the
// real ~15-60s gap after a pod starts, before metrics-server has scraped
// it) reports 0 for both CPU/memory, not an error -- consistent with
// get_metrics's own "zero if no data yet" (Story 4.2): an empty
// PodMetricsList is a legitimate, successful response, not a query
// failure.
func GetResourceUsageWith(ctx context.Context, client kubernetes.Interface, metricsClient metricsclientset.Interface, service string) (ResourceUsage, error) {
	ctx, cancel := context.WithTimeout(ctx, resourceUsageQueryTimeout)
	defer cancel()

	dep, err := client.AppsV1().Deployments(Namespace).Get(ctx, service, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return ResourceUsage{}, NewResourceUsageQueryError(fmt.Sprintf("deployment %q not found", service))
		}
		return ResourceUsage{}, NewResourceUsageQueryError(fmt.Sprintf("get deployment %q: %v", service, err))
	}

	var desired int32 = 1
	if dep.Spec.Replicas != nil {
		desired = *dep.Spec.Replicas
	}
	ready := dep.Status.ReadyReplicas

	podMetrics, err := metricsClient.MetricsV1beta1().PodMetricses(Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: resourceUsageLabelSelector(service),
	})
	if err != nil {
		return ResourceUsage{}, NewResourceUsageQueryError(fmt.Sprintf("list pod metrics for %q: %v", service, err))
	}

	// An empty podMetrics.Items (metrics-server hasn't scraped yet, the
	// well-known ~15-60s startup gap) leaves cpuMillicores/memoryBytes at
	// their zero value below -- the identical 0 a real, idle service with
	// real samples would also report. This is the same "genuinely zero"
	// vs. "no samples yet" design call metricsquery.Client.scalarQuery
	// makes independently for RED metrics; retrospective finding
	// (epic-4-retro-2026-09-18.md, minor grouped) notes neither story
	// cross-referenced the other's rationale.
	var cpuMillicores int64
	var memoryBytes int64
	for _, pm := range podMetrics.Items {
		for _, c := range pm.Containers {
			if cpu, ok := c.Usage[corev1.ResourceCPU]; ok {
				cpuMillicores += cpu.MilliValue()
			}
			if mem, ok := c.Usage[corev1.ResourceMemory]; ok {
				memoryBytes += mem.Value()
			}
		}
	}

	return ResourceUsage{
		CPUMillicores:   cpuMillicores,
		MemoryMiB:       memoryBytes / (1024 * 1024),
		ReplicasDesired: desired,
		ReplicasReady:   ready,
	}, nil
}
