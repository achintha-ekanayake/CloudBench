package k8sclient

import (
	"context"
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsfake "k8s.io/metrics/pkg/client/clientset/versioned/fake"
)

// podMetricsFixture builds a metrics-server PodMetrics fixture for
// service's pod named podName, carrying a single container's CPU/memory
// usage. It carries the same app.kubernetes.io/name=service label every
// domain-service Deployment's pod template already sets (e.g.
// catalog-deployment.yaml) -- GetResourceUsageWith's own production
// LabelSelector targets exactly this label, and the fake metrics
// clientset's generated List() (k8s.io/client-go's gentype.alsoFakeLister)
// does filter by it correctly, the same as any other client-gen fake --
// see TestGetResourceUsageWith_ExcludesOtherServicesPods, which relies on
// that real filtering rather than fixture sets happening to only ever
// contain one service.
func podMetricsFixture(podName, service, cpu, memory string) *metricsv1beta1.PodMetrics {
	return &metricsv1beta1.PodMetrics{
		ObjectMeta: metav1.ObjectMeta{
			Name:      podName,
			Namespace: Namespace,
			Labels:    map[string]string{"app.kubernetes.io/name": service},
		},
		Containers: []metricsv1beta1.ContainerMetrics{
			{
				Name: service,
				Usage: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse(cpu),
					corev1.ResourceMemory: resource.MustParse(memory),
				},
			},
		},
	}
}

// newMetricsFakeClientset builds a fake metrics clientset seeded with pms.
// Unlike the ordinary Kubernetes fake clientset (fake.NewSimpleClientset,
// used throughout this package), passing objects directly to
// metricsfake.NewSimpleClientset doesn't work here: the generic fake
// object tracker's Add() derives each object's storage key from its Kind
// via a naive pluralization heuristic ("PodMetrics" -> "podmetricses"),
// while PodMetricses' real generated client always queries the literal
// resource name "pods" (fake_podmetrics.go). Seeding through the tracker's
// own Create call with that exact GroupVersionResource sidesteps the
// mismatch so List() actually finds these fixtures.
func newMetricsFakeClientset(t *testing.T, pms ...*metricsv1beta1.PodMetrics) *metricsfake.Clientset {
	t.Helper()
	client := metricsfake.NewSimpleClientset()
	gvr := metricsv1beta1.SchemeGroupVersion.WithResource("pods")
	for _, pm := range pms {
		if err := client.Tracker().Create(gvr, pm, pm.Namespace); err != nil {
			t.Fatalf("seed PodMetrics fixture %q: %v", pm.Name, err)
		}
	}
	return client
}

// -- happy path, 1 replica --

// TestGetResourceUsageWith_OneReplicaReturnsAllFourFields covers the
// "normal, 1 replica" I/O Matrix row: all 4 fields populated, CPU/memory
// converted to millicores/MiB (never a raw resource.Quantity).
func TestGetResourceUsageWith_OneReplicaReturnsAllFourFields(t *testing.T) {
	client := fake.NewSimpleClientset(deploymentFixture("catalog", 1, 1))
	metricsClient := newMetricsFakeClientset(t, podMetricsFixture("catalog-abc", "catalog", "100m", "64Mi"))

	got, err := GetResourceUsageWith(context.Background(), client, metricsClient, "catalog")
	if err != nil {
		t.Fatalf("GetResourceUsageWith() error = %v, want nil", err)
	}
	if got.CPUMillicores != 100 {
		t.Errorf("CPUMillicores = %d, want 100", got.CPUMillicores)
	}
	if got.MemoryMiB != 64 {
		t.Errorf("MemoryMiB = %d, want 64", got.MemoryMiB)
	}
	if got.ReplicasDesired != 1 {
		t.Errorf("ReplicasDesired = %d, want 1", got.ReplicasDesired)
	}
	if got.ReplicasReady != 1 {
		t.Errorf("ReplicasReady = %d, want 1", got.ReplicasReady)
	}
}

// -- scaled to N replicas --

// TestGetResourceUsageWith_SumsAcrossAllPods covers the "scaled to N
// replicas" I/O Matrix row: CPU/memory are the *sum* across all matching
// pods, never one hardcoded pod, and replicas_desired/ready both read N.
func TestGetResourceUsageWith_SumsAcrossAllPods(t *testing.T) {
	client := fake.NewSimpleClientset(deploymentFixture("catalog", 3, 3))
	metricsClient := newMetricsFakeClientset(t,
		podMetricsFixture("catalog-1", "catalog", "100m", "64Mi"),
		podMetricsFixture("catalog-2", "catalog", "150m", "32Mi"),
		podMetricsFixture("catalog-3", "catalog", "50m", "16Mi"),
	)

	got, err := GetResourceUsageWith(context.Background(), client, metricsClient, "catalog")
	if err != nil {
		t.Fatalf("GetResourceUsageWith() error = %v, want nil", err)
	}
	if got.CPUMillicores != 300 {
		t.Errorf("CPUMillicores = %d, want 300 (sum across all 3 pods)", got.CPUMillicores)
	}
	if got.MemoryMiB != 112 {
		t.Errorf("MemoryMiB = %d, want 112 (sum across all 3 pods)", got.MemoryMiB)
	}
	if got.ReplicasDesired != 3 {
		t.Errorf("ReplicasDesired = %d, want 3", got.ReplicasDesired)
	}
	if got.ReplicasReady != 3 {
		t.Errorf("ReplicasReady = %d, want 3", got.ReplicasReady)
	}
}

// TestGetResourceUsageWith_ExcludesOtherServicesPods proves the
// app.kubernetes.io/name=<service> label selector actually restricts the
// sum to the target service's own pods: a "frontend" pod fixture is
// present in the same namespace alongside "catalog"'s, and must not
// contribute to catalog's reported usage. Without this test, a dropped or
// broken selector would sum every pod in the namespace and nothing else
// here would catch it (every other test's fixture set only ever contains
// one service, so the sum comes out identical whether or not filtering
// actually happened).
func TestGetResourceUsageWith_ExcludesOtherServicesPods(t *testing.T) {
	client := fake.NewSimpleClientset(deploymentFixture("catalog", 1, 1))
	metricsClient := newMetricsFakeClientset(t,
		podMetricsFixture("catalog-1", "catalog", "100m", "64Mi"),
		podMetricsFixture("frontend-1", "frontend", "500m", "512Mi"),
	)

	got, err := GetResourceUsageWith(context.Background(), client, metricsClient, "catalog")
	if err != nil {
		t.Fatalf("GetResourceUsageWith() error = %v, want nil", err)
	}
	if got.CPUMillicores != 100 {
		t.Errorf("CPUMillicores = %d, want 100 (frontend's 500m must be excluded)", got.CPUMillicores)
	}
	if got.MemoryMiB != 64 {
		t.Errorf("MemoryMiB = %d, want 64 (frontend's 512Mi must be excluded)", got.MemoryMiB)
	}
}

// -- metrics-server hasn't scraped yet --

// TestGetResourceUsageWith_NoSamplesYetReturnsZeroNotError covers the
// "metrics-server hasn't scraped yet" I/O Matrix row: an empty
// PodMetricsList (the real ~15-60s startup gap) reports 0 for CPU/memory,
// not an error -- while the replica fields still read the Deployment's
// real state.
func TestGetResourceUsageWith_NoSamplesYetReturnsZeroNotError(t *testing.T) {
	client := fake.NewSimpleClientset(deploymentFixture("catalog", 1, 1))
	metricsClient := metricsfake.NewSimpleClientset() // no PodMetrics at all yet

	got, err := GetResourceUsageWith(context.Background(), client, metricsClient, "catalog")
	if err != nil {
		t.Fatalf("GetResourceUsageWith() error = %v, want nil", err)
	}
	if got.CPUMillicores != 0 {
		t.Errorf("CPUMillicores = %d, want 0", got.CPUMillicores)
	}
	if got.MemoryMiB != 0 {
		t.Errorf("MemoryMiB = %d, want 0", got.MemoryMiB)
	}
	if got.ReplicasDesired != 1 || got.ReplicasReady != 1 {
		t.Errorf("replicas = %d/%d, want 1/1 (real Deployment state, unaffected by missing metrics)", got.ReplicasReady, got.ReplicasDesired)
	}
}

// -- deployment missing entirely (cluster drift) --

// TestGetResourceUsageWith_DeploymentMissingReturns502 covers the
// "deployment missing entirely" I/O Matrix row: a service_id that would be
// a valid domain service, but whose live Deployment isn't found, is a 502
// -- distinct from the 404 "not a domain service" case, which this
// function never even checks (that's api/resource_usage.go's job).
func TestGetResourceUsageWith_DeploymentMissingReturns502(t *testing.T) {
	client := fake.NewSimpleClientset() // no Deployment at all
	metricsClient := metricsfake.NewSimpleClientset()

	_, err := GetResourceUsageWith(context.Background(), client, metricsClient, "catalog")
	if err == nil {
		t.Fatal("GetResourceUsageWith() error = nil, want a 502 for a missing Deployment")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 {
		t.Fatalf("HTTPStatus = %d, want 502", lifecycleErr.HTTPStatus)
	}
	if lifecycleErr.Code != "resource_usage_query_failed" {
		t.Fatalf("Code = %q, want %q", lifecycleErr.Code, "resource_usage_query_failed")
	}
}

// -- metrics-server unreachable --

// TestGetResourceUsageWith_MetricsServerUnreachableReturns502 covers the
// "metrics-server unreachable" I/O Matrix row: the same 502 envelope/code
// as the Deployment-missing case -- both are "resource-usage query
// failed."
func TestGetResourceUsageWith_MetricsServerUnreachableReturns502(t *testing.T) {
	client := fake.NewSimpleClientset(deploymentFixture("catalog", 1, 1))
	metricsClient := metricsfake.NewSimpleClientset()
	metricsClient.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 10.0.0.1:443: connect: connection refused")
	})

	_, err := GetResourceUsageWith(context.Background(), client, metricsClient, "catalog")
	if err == nil {
		t.Fatal("GetResourceUsageWith() error = nil, want a 502 for an unreachable metrics-server")
	}
	var lifecycleErr *LifecycleError
	if !errors.As(err, &lifecycleErr) {
		t.Fatalf("error = %v, want a *LifecycleError", err)
	}
	if lifecycleErr.HTTPStatus != 502 {
		t.Fatalf("HTTPStatus = %d, want 502", lifecycleErr.HTTPStatus)
	}
	if lifecycleErr.Code != "resource_usage_query_failed" {
		t.Fatalf("Code = %q, want %q (same code path as the Deployment-missing case)", lifecycleErr.Code, "resource_usage_query_failed")
	}
}

// -- zero replicas is a valid, non-erroring state --

// TestGetResourceUsageWith_ZeroReplicasDeploymentReturnsRealCounts covers
// scale()'s own explicit zero-replicas acceptance (Story 2.2) reflected
// here: a Deployment scaled to 0 still resolves cleanly, with 0 desired/
// ready and (since no pods exist to report usage for) 0 CPU/memory.
func TestGetResourceUsageWith_ZeroReplicasDeploymentReturnsRealCounts(t *testing.T) {
	client := fake.NewSimpleClientset(deploymentFixture("catalog", 0, 0))
	metricsClient := metricsfake.NewSimpleClientset()

	got, err := GetResourceUsageWith(context.Background(), client, metricsClient, "catalog")
	if err != nil {
		t.Fatalf("GetResourceUsageWith() error = %v, want nil", err)
	}
	if got.ReplicasDesired != 0 || got.ReplicasReady != 0 {
		t.Errorf("replicas = %d/%d, want 0/0", got.ReplicasReady, got.ReplicasDesired)
	}
	if got.CPUMillicores != 0 || got.MemoryMiB != 0 {
		t.Errorf("usage = %d/%d, want 0/0 (no pods)", got.CPUMillicores, got.MemoryMiB)
	}
}

// -- unset .spec.replicas defaults to 1 --

// TestGetResourceUsageWith_NilReplicasDefaultsToOne covers the real state
// of a domain-service Deployment that has never been explicitly scaled:
// the chart deliberately omits .spec.replicas (Story 2.2's fix, so
// scale()'s live patch is never reverted by Helm), leaving it nil at the
// API level, not 0. Every other test in this file builds its fixture via
// deploymentFixture, which always sets a concrete non-nil value -- this is
// the only one exercising the real nil case ReplicasDesired's own nil
// check exists for.
func TestGetResourceUsageWith_NilReplicasDefaultsToOne(t *testing.T) {
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "catalog", Namespace: Namespace},
		Spec:       appsv1.DeploymentSpec{Replicas: nil},
		Status:     appsv1.DeploymentStatus{ReadyReplicas: 1},
	}
	client := fake.NewSimpleClientset(dep)
	metricsClient := metricsfake.NewSimpleClientset()

	got, err := GetResourceUsageWith(context.Background(), client, metricsClient, "catalog")
	if err != nil {
		t.Fatalf("GetResourceUsageWith() error = %v, want nil", err)
	}
	if got.ReplicasDesired != 1 {
		t.Errorf("ReplicasDesired = %d, want 1 (Kubernetes' own default when .spec.replicas is unset)", got.ReplicasDesired)
	}
}
