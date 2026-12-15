package k8sclient

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"cloudbench/internal/startup"
	"cloudbench/internal/warmup"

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
	return renderChartWithValues(t, nil)
}

// renderChartWithValues renders the embedded chart after letting mutate
// edit the chart's default values in place (nil mutate = pure defaults).
func renderChartWithValues(t *testing.T, mutate func(vals map[string]any)) map[string]string {
	t.Helper()

	chrt, err := loadEmbeddedChart()
	if err != nil {
		t.Fatalf("loadEmbeddedChart() error = %v, want nil", err)
	}
	if chrt.Metadata == nil || chrt.Metadata.Name != "cloudbench-benchmark" {
		t.Fatalf("chart metadata = %+v, want name %q", chrt.Metadata, "cloudbench-benchmark")
	}

	if mutate != nil {
		mutate(chrt.Values)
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

// renderChartExpectingError renders the embedded chart after mutate edits
// its values, and returns the render error instead of failing the test --
// the counterpart to renderChartWithValues, for the templates that
// deliberately refuse to render on an out-of-range value (Story 3's
// prometheus.scrapeIntervalSeconds guard). It fails the test only if the
// render unexpectedly succeeds, since a guard that silently renders is the
// bug being tested for.
func renderChartExpectingError(t *testing.T, mutate func(vals map[string]any)) error {
	t.Helper()

	chrt, err := loadEmbeddedChart()
	if err != nil {
		t.Fatalf("loadEmbeddedChart() error = %v, want nil", err)
	}
	mutate(chrt.Values)

	renderValues, err := chartutil.ToRenderValues(chrt, chrt.Values, common.ReleaseOptions{
		Name:      ReleaseName,
		Namespace: Namespace,
		IsInstall: true,
	}, nil)
	if err != nil {
		// ToRenderValues itself only coalesces values; a guard implemented
		// with `fail` surfaces from engine.Render below, not here.
		t.Fatalf("ToRenderValues() error = %v, want nil", err)
	}

	if _, err := engine.Render(chrt, renderValues); err != nil {
		return err
	}
	t.Fatal("engine.Render() error = nil, want a render failure")
	return nil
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
		"/control-plane-deployment.yaml",
		"/control-plane-service.yaml",
		// Retrospective Finding D (epic-4-retro-2026-09-18.md): control-plane's
		// own dedicated ServiceAccount, so metrics-server-controlplane-
		// clusterrolebinding.yaml's grant doesn't leak to "default".
		"control-plane-serviceaccount.yaml",
		"/frontend-deployment.yaml",
		"/frontend-service.yaml",
		// Story 2.1's full four-service topology: the three new domain
		// services plus their datastores (AD-6, AD-8, AD-19). Leading "/"
		// on catalog/orders' own filenames disambiguates them from
		// postgres-catalog-*/postgres-orders-* below, which otherwise
		// share the same filename suffix (findRenderedFile matches on
		// suffix).
		"/catalog-deployment.yaml",
		"/catalog-service.yaml",
		"/checkout-deployment.yaml",
		"/checkout-service.yaml",
		"/orders-deployment.yaml",
		"/orders-service.yaml",
		"postgres-catalog-statefulset.yaml",
		"postgres-catalog-service.yaml",
		"postgres-catalog-secret.yaml",
		"postgres-orders-statefulset.yaml",
		"postgres-orders-service.yaml",
		"postgres-orders-secret.yaml",
		"redis-statefulset.yaml",
		"redis-service.yaml",
		"nats-statefulset.yaml",
		"nats-service.yaml",
		// Story 3.1: Metadata's static declaration.
		"metadata-configmap.yaml",
		// Story 4.1: minimal static-scrape Prometheus (AD-4, AD-11).
		"prometheus-deployment.yaml",
		"prometheus-service.yaml",
		"prometheus-config.yaml",
		// Per-pod scrape discovery: Prometheus's own identity and pods grant.
		"prometheus-serviceaccount.yaml",
		"prometheus-role.yaml",
		"prometheus-rolebinding.yaml",
		// Story 4.3: metrics-server + its RBAC/APIService (AD-1, AD-17) --
		// the first component in this chart needing any RBAC.
		"metrics-server-serviceaccount.yaml",
		"metrics-server-clusterrole.yaml",
		"metrics-server-aggregated-clusterrole.yaml",
		"metrics-server-clusterrolebinding.yaml",
		"metrics-server-auth-delegator-clusterrolebinding.yaml",
		"metrics-server-controlplane-clusterrolebinding.yaml",
		"metrics-server-rolebinding.yaml",
		"metrics-server-deployment.yaml",
		"metrics-server-service.yaml",
		"metrics-server-apiservice.yaml",
		// Story 6.1: fault-daemon's own identity/workload, plus
		// control-plane's RBAC extension for the pods it needs to touch,
		// plus the shared-secret bearer token authenticating calls between
		// the two (review finding: fault-daemon had no authentication).
		"fault-daemon-serviceaccount.yaml",
		"fault-daemon-daemonset.yaml",
		"control-plane-fault-role.yaml",
		"control-plane-fault-rolebinding.yaml",
		"fault-daemon-token-secret.yaml",
		// control-plane's own in-cluster `serve` read access (live-cluster
		// finding: without it serve exits at startup).
		"control-plane-serve-role.yaml",
		"control-plane-serve-rolebinding.yaml",
	}
	for _, want := range wantFiles {
		content := findRenderedFile(t, rendered, want)
		if strings.TrimSpace(content) == "" {
			t.Errorf("rendered %q is empty", want)
		}
	}

	// AD-20: literal Service names, no fullname/release-name prefixing.
	wantLiteralNames := map[string]string{
		"/control-plane-service.yaml":   "control-plane",
		"/frontend-service.yaml":        "frontend",
		"/catalog-service.yaml":         "catalog",
		"/checkout-service.yaml":        "checkout",
		"/orders-service.yaml":          "orders",
		"postgres-catalog-service.yaml": "postgres-catalog",
		"postgres-orders-service.yaml":  "postgres-orders",
		"redis-service.yaml":            "redis",
		"nats-service.yaml":             "nats",
		"prometheus-service.yaml":       "prometheus",
		"metrics-server-service.yaml":   "metrics-server",
	}
	for file, name := range wantLiteralNames {
		content := findRenderedFile(t, rendered, file)
		if !strings.Contains(content, "name: "+name+"\n") {
			t.Errorf("%s does not pin the literal Service name %q:\n%s", file, name, content)
		}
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
		{"control-plane-deployment.yaml", []string{"serve", "--addr", ":8080", "--prometheus-addr", "http://prometheus:9090"}},
		{"frontend-deployment.yaml", []string{"--addr", ":8080"}},
		{"catalog-deployment.yaml", []string{
			"--addr", ":8080",
			"--redis-addr", "redis:6379",
			"--postgres-host", "postgres-catalog",
			"--postgres-port", "5432",
			"--postgres-user", "cloudbench",
			"--postgres-db", "catalog",
		}},
		{"checkout-deployment.yaml", []string{
			"--addr", ":8080",
			"--nats-url", "nats://nats:4222",
		}},
		{"orders-deployment.yaml", []string{
			"--addr", ":8080",
			"--nats-url", "nats://nats:4222",
			"--postgres-host", "postgres-orders",
			"--postgres-port", "5432",
			"--postgres-user", "cloudbench",
			"--postgres-db", "orders",
		}},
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

// statefulSetShape is the minimal shape needed to pull the container image
// and the presence of volumeClaimTemplates out of a rendered StatefulSet
// manifest.
type statefulSetShape struct {
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Image string   `json:"image"`
					Args  []string `json:"args"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
		VolumeClaimTemplates []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"volumeClaimTemplates"`
	} `json:"spec"`
}

// TestLoadEmbeddedChart_DatastoreImagesAndPVCs guards two of Story 2.1's
// frozen decisions at once: each datastore's image is pinned to
// ARCHITECTURE-SPINE.md's Stack table (not left floating on a "latest"-
// style tag), and each gets its own PVC via volumeClaimTemplates (AD-8's
// "own Postgres instance", and the same "PVC templates we write ourselves"
// decision extended to Redis/NATS) rather than sharing storage or using no
// persistent volume at all.
func TestLoadEmbeddedChart_DatastoreImagesAndPVCs(t *testing.T) {
	rendered := renderChart(t)

	cases := []struct {
		fileSuffix string
		wantImage  string
	}{
		{"postgres-catalog-statefulset.yaml", "postgres:18.6"},
		{"postgres-orders-statefulset.yaml", "postgres:18.6"},
		{"redis-statefulset.yaml", "redis:8.10"},
		{"nats-statefulset.yaml", "nats:2.14.6"},
	}

	for _, tc := range cases {
		content := findRenderedFile(t, rendered, tc.fileSuffix)

		var sts statefulSetShape
		if err := yaml.Unmarshal([]byte(content), &sts); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.fileSuffix, err)
		}
		if len(sts.Spec.Template.Spec.Containers) != 1 {
			t.Fatalf("%s: containers = %d, want 1", tc.fileSuffix, len(sts.Spec.Template.Spec.Containers))
		}
		if got := sts.Spec.Template.Spec.Containers[0].Image; got != tc.wantImage {
			t.Errorf("%s: image = %q, want %q", tc.fileSuffix, got, tc.wantImage)
		}
		if len(sts.Spec.VolumeClaimTemplates) != 1 {
			t.Errorf("%s: volumeClaimTemplates = %d, want 1 (own PVC)", tc.fileSuffix, len(sts.Spec.VolumeClaimTemplates))
		}
	}

	// AD-19: NATS must run with JetStream enabled and a file-backed store.
	natsContent := findRenderedFile(t, rendered, "nats-statefulset.yaml")
	var natsSts statefulSetShape
	if err := yaml.Unmarshal([]byte(natsContent), &natsSts); err != nil {
		t.Fatalf("unmarshal nats-statefulset.yaml: %v", err)
	}
	if len(natsSts.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("nats-statefulset.yaml: containers = %d, want 1", len(natsSts.Spec.Template.Spec.Containers))
	}
	natsArgs := natsSts.Spec.Template.Spec.Containers[0].Args
	if !reflect.DeepEqual(natsArgs, []string{"--jetstream", "--store_dir", "/data"}) {
		t.Errorf("nats args = %v, want [--jetstream --store_dir /data] (AD-19)", natsArgs)
	}
}

// secretEnvVarShape is the minimal shape needed to check whether a
// Deployment/StatefulSet's container sources a named env var from a
// Secret (valueFrom.secretKeyRef) rather than a literal value.
type secretEnvVarShape struct {
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Env []struct {
						Name      string `json:"name"`
						Value     string `json:"value"`
						ValueFrom *struct {
							SecretKeyRef *struct {
								Name string `json:"name"`
								Key  string `json:"key"`
							} `json:"secretKeyRef"`
						} `json:"valueFrom"`
					} `json:"env"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

// TestLoadEmbeddedChart_PostgresPasswordFromSecret guards the credentials
// fix: POSTGRES_PASSWORD must never be a plaintext env value or container
// arg (visible via `kubectl get pod -o yaml`/`ps`) anywhere it's
// consumed -- both Postgres's own StatefulSet and catalog's/orders'
// Deployments must source it via secretKeyRef instead.
func TestLoadEmbeddedChart_PostgresPasswordFromSecret(t *testing.T) {
	rendered := renderChart(t)

	cases := []struct {
		fileSuffix string
		secretName string
	}{
		{"postgres-catalog-statefulset.yaml", "postgres-catalog-credentials"},
		{"postgres-orders-statefulset.yaml", "postgres-orders-credentials"},
		{"/catalog-deployment.yaml", "postgres-catalog-credentials"},
		{"/orders-deployment.yaml", "postgres-orders-credentials"},
	}

	for _, tc := range cases {
		content := findRenderedFile(t, rendered, tc.fileSuffix)

		// The default password (values.yaml's postgresCatalog/
		// postgresOrders.password: "cloudbench") must never appear as a
		// bare arg/value token in this manifest -- it must only reach the
		// container via the Secret's own (separately rendered and
		// asserted) stringData.
		if strings.Contains(content, "--postgres-dsn") || strings.Contains(content, "cloudbench:cloudbench@") {
			t.Errorf("%s: appears to still embed a plaintext DSN/password:\n%s", tc.fileSuffix, content)
		}

		var shape secretEnvVarShape
		if err := yaml.Unmarshal([]byte(content), &shape); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.fileSuffix, err)
		}
		if len(shape.Spec.Template.Spec.Containers) != 1 {
			t.Fatalf("%s: containers = %d, want 1", tc.fileSuffix, len(shape.Spec.Template.Spec.Containers))
		}

		var found bool
		for _, env := range shape.Spec.Template.Spec.Containers[0].Env {
			if env.Name != "POSTGRES_PASSWORD" {
				continue
			}
			found = true
			if env.Value != "" {
				t.Errorf("%s: POSTGRES_PASSWORD has a literal value %q, want it sourced from a Secret", tc.fileSuffix, env.Value)
			}
			if env.ValueFrom == nil || env.ValueFrom.SecretKeyRef == nil {
				t.Fatalf("%s: POSTGRES_PASSWORD has no valueFrom.secretKeyRef", tc.fileSuffix)
			}
			if env.ValueFrom.SecretKeyRef.Name != tc.secretName {
				t.Errorf("%s: POSTGRES_PASSWORD secretKeyRef.name = %q, want %q", tc.fileSuffix, env.ValueFrom.SecretKeyRef.Name, tc.secretName)
			}
			if env.ValueFrom.SecretKeyRef.Key != "password" {
				t.Errorf("%s: POSTGRES_PASSWORD secretKeyRef.key = %q, want %q", tc.fileSuffix, env.ValueFrom.SecretKeyRef.Key, "password")
			}
		}
		if !found {
			t.Errorf("%s: no POSTGRES_PASSWORD env var found", tc.fileSuffix)
		}
	}
}

// TestLoadEmbeddedChart_SecretsCarryCredentials verifies both Postgres
// credential Secrets render with the expected username/password keys, so
// the secretKeyRef's referenced by TestLoadEmbeddedChart_
// PostgresPasswordFromSecret actually resolve to something at apply time.
func TestLoadEmbeddedChart_SecretsCarryCredentials(t *testing.T) {
	rendered := renderChart(t)

	type secretShape struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		StringData struct {
			Username string `json:"username"`
			Password string `json:"password"`
		} `json:"stringData"`
	}

	cases := []struct {
		fileSuffix string
		wantName   string
	}{
		{"postgres-catalog-secret.yaml", "postgres-catalog-credentials"},
		{"postgres-orders-secret.yaml", "postgres-orders-credentials"},
	}
	for _, tc := range cases {
		content := findRenderedFile(t, rendered, tc.fileSuffix)

		var secret secretShape
		if err := yaml.Unmarshal([]byte(content), &secret); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.fileSuffix, err)
		}
		if secret.Metadata.Name != tc.wantName {
			t.Errorf("%s: metadata.name = %q, want %q", tc.fileSuffix, secret.Metadata.Name, tc.wantName)
		}
		if secret.StringData.Username == "" || secret.StringData.Password == "" {
			t.Errorf("%s: stringData username/password = %q/%q, want both non-empty", tc.fileSuffix, secret.StringData.Username, secret.StringData.Password)
		}
	}
}

// probesShape is the minimal shape needed to pull each probe's HTTP path
// out of a rendered Deployment manifest.
type probesShape struct {
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					ReadinessProbe struct {
						HTTPGet struct {
							Path string `json:"path"`
						} `json:"httpGet"`
					} `json:"readinessProbe"`
					LivenessProbe struct {
						HTTPGet struct {
							Path string `json:"path"`
						} `json:"httpGet"`
					} `json:"livenessProbe"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

// TestLoadEmbeddedChart_ReadinessChecksRealDependencies guards the
// highest-severity finding from review: catalog/checkout/orders must be
// pulled out of their Service's endpoints when their actual dependency
// (Redis/Postgres/NATS) is unreachable, not just when the process is up.
// Their readinessProbe must hit /readyz (a real dependency check,
// cmd/<service>/main.go's newReadinessHandler) while livenessProbe stays
// on the simple static /healthz -- restarting a process whose dependency
// is merely unreachable wouldn't fix anything. control-plane/frontend have
// no such per-request dependency to check and are untouched by this fix,
// so they're asserted separately, still on /healthz for both probes.
func TestLoadEmbeddedChart_ReadinessChecksRealDependencies(t *testing.T) {
	rendered := renderChart(t)

	readyzCases := []string{"/catalog-deployment.yaml", "/checkout-deployment.yaml", "/orders-deployment.yaml"}
	for _, fileSuffix := range readyzCases {
		content := findRenderedFile(t, rendered, fileSuffix)

		var dep probesShape
		if err := yaml.Unmarshal([]byte(content), &dep); err != nil {
			t.Fatalf("unmarshal %s: %v", fileSuffix, err)
		}
		if len(dep.Spec.Template.Spec.Containers) != 1 {
			t.Fatalf("%s: containers = %d, want 1", fileSuffix, len(dep.Spec.Template.Spec.Containers))
		}
		c := dep.Spec.Template.Spec.Containers[0]
		if c.ReadinessProbe.HTTPGet.Path != "/readyz" {
			t.Errorf("%s: readinessProbe path = %q, want %q", fileSuffix, c.ReadinessProbe.HTTPGet.Path, "/readyz")
		}
		if c.LivenessProbe.HTTPGet.Path != "/healthz" {
			t.Errorf("%s: livenessProbe path = %q, want %q", fileSuffix, c.LivenessProbe.HTTPGet.Path, "/healthz")
		}
	}

	healthzOnlyCases := []string{"/control-plane-deployment.yaml", "/frontend-deployment.yaml"}
	for _, fileSuffix := range healthzOnlyCases {
		content := findRenderedFile(t, rendered, fileSuffix)

		var dep probesShape
		if err := yaml.Unmarshal([]byte(content), &dep); err != nil {
			t.Fatalf("unmarshal %s: %v", fileSuffix, err)
		}
		c := dep.Spec.Template.Spec.Containers[0]
		if c.ReadinessProbe.HTTPGet.Path != "/healthz" {
			t.Errorf("%s: readinessProbe path = %q, want %q (unchanged by this fix)", fileSuffix, c.ReadinessProbe.HTTPGet.Path, "/healthz")
		}
		if c.LivenessProbe.HTTPGet.Path != "/healthz" {
			t.Errorf("%s: livenessProbe path = %q, want %q", fileSuffix, c.LivenessProbe.HTTPGet.Path, "/healthz")
		}
	}
}

// TestLoadEmbeddedChart_DomainServiceDeploymentsOmitReplicas is Story 2.2's
// chart-render regression test: the four domain-service Deployment
// templates (catalog, checkout, orders, frontend) must never hardcode
// .spec.replicas again. If they did, Helm's three-way merge would revert a
// live scale() change back to the hardcoded value on the next deploy() --
// exactly the bug this story's chart fix (Code Map) exists to prevent.
// control-plane-deployment.yaml is deliberately excluded: it is never a
// scale() target and is left hardcoded on purpose.
func TestLoadEmbeddedChart_DomainServiceDeploymentsOmitReplicas(t *testing.T) {
	rendered := renderChart(t)

	type replicasShape struct {
		Spec struct {
			Replicas *int32 `json:"replicas"`
		} `json:"spec"`
	}

	for _, fileSuffix := range []string{
		"/catalog-deployment.yaml",
		"/checkout-deployment.yaml",
		"/orders-deployment.yaml",
		"/frontend-deployment.yaml",
	} {
		content := findRenderedFile(t, rendered, fileSuffix)

		var dep replicasShape
		if err := yaml.Unmarshal([]byte(content), &dep); err != nil {
			t.Fatalf("unmarshal %s: %v", fileSuffix, err)
		}
		if dep.Spec.Replicas != nil {
			t.Errorf("%s: spec.replicas = %d, want absent (scale() owns this field via a direct client-go patch, outside Helm)", fileSuffix, *dep.Spec.Replicas)
		}
		if strings.Contains(content, "replicas:") {
			t.Errorf("%s: rendered manifest unexpectedly contains a literal \"replicas:\" key:\n%s", fileSuffix, content)
		}
	}
}

// domainResourcesShape is the minimal shape needed to read a domain
// Deployment's first container's resources.
type domainResourcesShape struct {
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Resources struct {
						Requests map[string]string `json:"requests"`
						Limits   map[string]string `json:"limits"`
					} `json:"resources"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

func domainResources(t *testing.T, rendered map[string]string, service string) (requests, limits map[string]string) {
	t.Helper()
	var dep domainResourcesShape
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, "/"+service+"-deployment.yaml")), &dep); err != nil {
		t.Fatalf("unmarshal %s deployment: %v", service, err)
	}
	if len(dep.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("%s: %d containers, want 1", service, len(dep.Spec.Template.Spec.Containers))
	}
	r := dep.Spec.Template.Spec.Containers[0].Resources
	return r.Requests, r.Limits
}

// TestLoadEmbeddedChart_DomainServiceResourcesMatchMetadata pins each domain
// Deployment's default CPU/memory requests and limits to the figures its
// metadata.yaml entry declares (Story 2, CAP-6), so the two cannot drift
// silently; a CPU-utilisation HPA needs a CPU request to report anything.
func TestLoadEmbeddedChart_DomainServiceResourcesMatchMetadata(t *testing.T) {
	rendered := renderChart(t)

	var cm metadataConfigMapShape
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, "metadata-configmap.yaml")), &cm); err != nil {
		t.Fatalf("unmarshal metadata-configmap.yaml: %v", err)
	}
	var doc Metadata
	if err := yaml.Unmarshal([]byte(cm.Data["metadata.yaml"]), &doc); err != nil {
		t.Fatalf("unmarshal embedded metadata.yaml: %v", err)
	}

	checked := 0
	for _, svc := range doc.Services {
		if svc.Resources == nil {
			continue
		}
		requests, limits := domainResources(t, rendered, svc.Name)
		wantCPU := fmt.Sprintf("%dm", svc.Resources.CPUMillicores)
		wantMem := fmt.Sprintf("%dMi", svc.Resources.MemoryMiB)
		for label, got := range map[string]map[string]string{"requests": requests, "limits": limits} {
			if len(got) != 2 || got["cpu"] != wantCPU || got["memory"] != wantMem {
				t.Errorf("%s %s = %v, want cpu %s memory %s (metadata.yaml)", svc.Name, label, got, wantCPU, wantMem)
			}
		}
		checked++
	}
	if checked != 4 {
		t.Errorf("checked %d domain services, want 4", checked)
	}
}

// TestLoadEmbeddedChart_DomainServiceResourcesOverride verifies, for each
// domain service, that overriding its own requests and limits changes only
// that service's Deployment -- so a template reading another service's
// values block (identical defaults would hide it) fails here.
func TestLoadEmbeddedChart_DomainServiceResourcesOverride(t *testing.T) {
	services := []string{"frontend", "catalog", "checkout", "orders"}
	base := renderChart(t)

	for _, target := range services {
		rendered := renderChartWithValues(t, func(vals map[string]any) {
			svc, ok := vals[target].(map[string]any)
			if !ok {
				t.Fatalf("values[%q] is %T, want map", target, vals[target])
			}
			res, ok := svc["resources"].(map[string]any)
			if !ok {
				t.Fatalf("values[%q].resources is %T, want map", target, svc["resources"])
			}
			res["requests"] = map[string]any{"cpu": "111m", "memory": "111Mi"}
			res["limits"] = map[string]any{"cpu": "222m", "memory": "222Mi"}
		})

		for _, svc := range services {
			gotReq, gotLim := domainResources(t, rendered, svc)
			wantReq, wantLim := domainResources(t, base, svc)
			if svc == target {
				wantReq = map[string]string{"cpu": "111m", "memory": "111Mi"}
				wantLim = map[string]string{"cpu": "222m", "memory": "222Mi"}
			}
			if !reflect.DeepEqual(gotReq, wantReq) || !reflect.DeepEqual(gotLim, wantLim) {
				t.Errorf("override %s: %s requests/limits = %v/%v, want %v/%v", target, svc, gotReq, gotLim, wantReq, wantLim)
			}
		}
	}
}

// resourceScope is the minimal shape needed to check a rendered manifest's
// kind and namespace scoping.
type resourceScope struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Namespace string `json:"namespace"`
	} `json:"metadata"`
}

// namespacedResourceKinds allowlists the kinds this chart is currently
// known to render (confirmed via `grep -h '^kind:' templates/*.yaml`):
// Deployment (control-plane + the four domain services), StatefulSet (both
// Postgres instances, Redis, NATS), Service (one per component), Secret
// (Postgres credentials), and ServiceAccount (metrics-server, Story 4.3).
// Deliberately an allowlist, not a denylist of known cluster-scoped kinds
// (ClusterRole, StorageClass, ...): a denylist only catches kinds someone
// thought to list, so a future addition of any OTHER cluster-scoped kind
// (PriorityClass, CustomResourceDefinition, ValidatingWebhookConfiguration,
// ...) would silently escape it. An allowlist fails loudly on anything
// unexpected, cluster-scoped or not -- which is what a regression guard
// for teardown()'s namespace-delete cascade (k8sclient/teardown.go, Story
// 2.3) should do.
var namespacedResourceKinds = map[string]bool{
	"Deployment":     true,
	"StatefulSet":    true,
	"Service":        true,
	"Secret":         true,
	"ConfigMap":      true, // Story 3.1: Metadata's static declaration
	"ServiceAccount": true, // Story 4.3: metrics-server's own identity
	// RoleBinding is itself a namespaced kind (unlike ClusterRoleBinding
	// below) -- metrics-server-rolebinding.yaml just renders into
	// kube-system rather than the release namespace, which the separate
	// crossNamespaceFiles carve-out below handles.
	"RoleBinding": true,
	// Story 6.1: control-plane-fault-role.yaml's own namespace-scoped Role
	// (pods get/list, pods/ephemeralcontainers) -- unlike metrics-server's
	// ClusterRole/ClusterRoleBinding (Story 4.3), a plain Role is itself
	// namespaced and is fully removed by teardown()'s namespace-delete
	// cascade, so it belongs in this allowlist, not
	// clusterScopedResourceKinds below.
	"Role": true,
	// Story 6.1: fault-daemon-daemonset.yaml's DaemonSet -- a namespaced
	// kind (like Deployment/StatefulSet above), despite scheduling one pod
	// per *node*: the DaemonSet object itself still lives in, and is
	// removed by teardown()'s namespace-delete cascade along with, the
	// release namespace.
	"DaemonSet": true,
}

// clusterScopedResourceKinds is Story 4.3's own deliberate, narrow carve-out
// from namespacedResourceKinds' guard below: metrics-server is the first
// component in this chart needing RBAC/aggregation resources at all
// (spec-4-3's Always section), and ClusterRole/ClusterRoleBinding/
// APIService are inherently cluster-scoped -- no namespace could make them
// otherwise. teardown()'s namespace-delete cascade (Story 2.3) genuinely
// cannot remove these: that is an accepted, known gap this story doesn't
// close (not in its Code Map), not an oversight -- a future story can
// extend teardown() to enumerate and delete them explicitly if that's ever
// needed. This map exists so that gap is a single, explicit, documented
// exception rather than silently loosening namespacedResourceKinds itself
// (which would blind this guard to a genuinely new namespaced-kind
// regression too).
var clusterScopedResourceKinds = map[string]bool{
	"ClusterRole":        true,
	"ClusterRoleBinding": true,
	"APIService":         true,
}

// crossNamespaceFiles allowlists the one file that legitimately renders
// into a namespace other than the release namespace: metrics-server's
// RoleBinding into kube-system (metrics-server-rolebinding.yaml), required
// by the aggregation layer itself (see that file's own comment). Matched
// on the rendered file's name suffix, mirroring findRenderedFile.
var crossNamespaceFiles = []string{"metrics-server-rolebinding.yaml"}

// TestLoadEmbeddedChart_AllResourcesAreNamespaceScoped is Story 2.3's
// regression guard for teardown()'s *second*, defense-in-depth cleanup
// step: TeardownWith (k8sclient/teardown.go) calls Helm's own uninstall()
// first, which removes every resource tracked in the release manifest
// regardless of namespace or cluster-scope -- metrics-server's RBAC/
// APIService objects (Story 4.3) are chart-templated and so are already
// covered by that primary mechanism in the normal deploy/teardown cycle.
// Only *after* uninstall() does TeardownWith delete the cloudbench
// namespace itself, cascading to remove anything Helm doesn't track (the
// placeholder Secret/PVC, Helm's own release-storage Secrets, the
// lifecycle lock Lease) "for free," without enumerating resource types.
// That narrower, second-line guarantee only holds as long as the chart
// never (a) renders a resource into a different/hardcoded namespace, which
// would escape the cascade, or (b) introduces a cluster-scoped resource
// kind, which namespace deletion cannot touch at all. Neither was true
// before Story 4.3; Story 4.3 deliberately introduces both for
// metrics-server's own RBAC/aggregation (clusterScopedResourceKinds/
// crossNamespaceFiles above) -- an accepted gap in this *second* safety
// net specifically, not in teardown()'s actual overall cleanup guarantee,
// which Helm's own uninstall already provides. This test carves those
// exceptions out explicitly, while still catching any OTHER, unplanned
// drift the same way it always has.
func TestLoadEmbeddedChart_AllResourcesAreNamespaceScoped(t *testing.T) {
	rendered := renderChart(t)
	if len(rendered) == 0 {
		t.Fatal("renderChart() returned no files")
	}

	for name, content := range rendered {
		if strings.TrimSpace(content) == "" {
			continue // e.g. NOTES.txt or a conditionally-empty template
		}

		var res resourceScope
		if err := yaml.Unmarshal([]byte(content), &res); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}

		if clusterScopedResourceKinds[res.Kind] {
			continue // Story 4.3's accepted exception -- see doc comment above
		}
		if !namespacedResourceKinds[res.Kind] {
			t.Errorf("%s: kind %q is not in namespacedResourceKinds -- if it's cluster-scoped, teardown()'s namespace-delete cascade cannot remove it, breaking Story 2.3's AC; if it's a new namespaced kind, add it to the allowlist", name, res.Kind)
		}

		crossNamespaceAllowed := false
		for _, suffix := range crossNamespaceFiles {
			if strings.HasSuffix(name, suffix) {
				crossNamespaceAllowed = true
				break
			}
		}
		if !crossNamespaceAllowed && res.Metadata.Namespace != "" && res.Metadata.Namespace != Namespace {
			t.Errorf("%s: metadata.namespace = %q, want empty (inherits the release namespace) or %q -- a different namespace would escape teardown()'s cascade", name, res.Metadata.Namespace, Namespace)
		}
	}
}

// metadataConfigMapShape is the minimal shape needed to pull a rendered
// ConfigMap's literal name and its embedded metadata.yaml content out of a
// rendered manifest.
type metadataConfigMapShape struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Data map[string]string `json:"data"`
}

// Deliberately not checked here (Story 3.1's scope is epics.md's literal
// AC -- referential integrity -- not semantic validation): whether a
// dependency's kind matches its endpoints' node types (e.g. a db/cache
// edge terminating at a domain service rather than a datastore), and
// whether an explicit `kind: ""` on a service should count as malformed.
// Epic 3 retro Finding B: this was expected to become Story 3.3's job, but
// Metadata.Validate (metadata.go) shipped without it -- a deliberate
// descope, not an oversight left undone. See deferred-work.md and
// epic-3-context.md's Cross-Story Dependencies section.

// TestLoadEmbeddedChart_MetadataConfigMap is Story 3.1's chart-render test:
// the rendered "cloudbench-metadata" ConfigMap must carry AD-12's schema
// verbatim (via .Files.Get, never re-derived through values.yaml), and
// epics.md's own acceptance criterion -- "its dependency topology
// references only services present in its own service list" -- is a
// literal, single-pass check this test performs directly, mechanically,
// rather than trusting hand-authored YAML to stay correct as it's edited.
func TestLoadEmbeddedChart_MetadataConfigMap(t *testing.T) {
	rendered := renderChart(t)
	content := findRenderedFile(t, rendered, "metadata-configmap.yaml")

	var cm metadataConfigMapShape
	if err := yaml.Unmarshal([]byte(content), &cm); err != nil {
		t.Fatalf("unmarshal metadata-configmap.yaml: %v", err)
	}
	if cm.Metadata.Name != "cloudbench-metadata" {
		t.Errorf("ConfigMap name = %q, want %q (AD-12: shipped as a ConfigMap by the Helm chart)", cm.Metadata.Name, "cloudbench-metadata")
	}
	if len(cm.Data) != 1 {
		t.Errorf("ConfigMap data has %d keys, want exactly 1 (metadata.yaml) -- got %v", len(cm.Data), keysOf(cm.Data))
	}

	raw, ok := cm.Data["metadata.yaml"]
	if !ok {
		t.Fatal(`ConfigMap data has no "metadata.yaml" key`)
	}

	var doc Metadata
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal embedded metadata.yaml: %v", err)
	}

	// wantDomainServices carries AD-12's worked-example values verbatim, so
	// this test catches a later edit that silently changes or swaps two
	// services' numbers -- not just a structural check that slo/resources
	// exist.
	type wantSLOResources struct {
		latencyP99Ms  float64
		errorRateMax  float64
		cpuMillicores int
		memoryMiB     int
	}
	wantDomainServices := map[string]wantSLOResources{
		// frontend's memoryMiB is the one figure here that is MEASURED rather
		// than AD-12's authored illustration: 64 from a 10 Mi peak working set
		// under the section 6 probe's dialled load (2026-12-14), provenance in
		// the chart's values.yaml. AD-12's worked example carries the same
		// value, so this test and the architecture document still agree.
		"frontend": {latencyP99Ms: 200, errorRateMax: 0.01, cpuMillicores: 250, memoryMiB: 384},
		"catalog":  {latencyP99Ms: 150, errorRateMax: 0.01, cpuMillicores: 250, memoryMiB: 256},
		"checkout": {latencyP99Ms: 200, errorRateMax: 0.01, cpuMillicores: 250, memoryMiB: 128},
		"orders":   {latencyP99Ms: 300, errorRateMax: 0.01, cpuMillicores: 250, memoryMiB: 256},
	}
	wantDatastores := map[string]bool{"postgres-catalog": true, "postgres-orders": true, "redis": true, "nats": true}
	seen := map[string]bool{}

	for _, svc := range doc.Services {
		if seen[svc.Name] {
			t.Errorf("services: %q declared more than once", svc.Name)
		}
		seen[svc.Name] = true

		switch want, isDomainService := wantDomainServices[svc.Name]; {
		case isDomainService:
			if svc.SLO == nil {
				t.Errorf("%s: slo missing, want it declared (a domain service)", svc.Name)
			} else if svc.SLO.LatencyP99Ms != want.latencyP99Ms || svc.SLO.ErrorRateMax != want.errorRateMax {
				t.Errorf("%s: slo = %+v, want {LatencyP99Ms:%v ErrorRateMax:%v} (AD-12's worked example)", svc.Name, svc.SLO, want.latencyP99Ms, want.errorRateMax)
			}
			if svc.Resources == nil {
				t.Errorf("%s: resources missing, want it declared (a domain service)", svc.Name)
			} else if svc.Resources.CPUMillicores != want.cpuMillicores || svc.Resources.MemoryMiB != want.memoryMiB {
				t.Errorf("%s: resources = %+v, want {CPUMillicores:%v MemoryMiB:%v} (AD-12's worked example)", svc.Name, svc.Resources, want.cpuMillicores, want.memoryMiB)
			}
			if svc.Kind != "" {
				t.Errorf("%s: kind = %q, want empty (domain services have no kind)", svc.Name, svc.Kind)
			}
		case wantDatastores[svc.Name]:
			if svc.Kind != "datastore" {
				t.Errorf("%s: kind = %q, want %q", svc.Name, svc.Kind, "datastore")
			}
			if svc.SLO != nil {
				t.Errorf("%s: slo declared, want absent (a datastore)", svc.Name)
			}
			if svc.Resources != nil {
				t.Errorf("%s: resources declared, want absent (a datastore)", svc.Name)
			}
		default:
			t.Errorf("services: unexpected entry %q, not one of the four domain services or four datastores", svc.Name)
		}
	}
	for name := range wantDomainServices {
		if !seen[name] {
			t.Errorf("services: missing domain service %q", name)
		}
	}
	for name := range wantDatastores {
		if !seen[name] {
			t.Errorf("services: missing datastore %q", name)
		}
	}

	// epics.md's own AC: "its dependency topology references only
	// services present in its own service list" -- checked directly,
	// not assumed from careful hand-authoring.
	if len(doc.Dependencies) == 0 {
		t.Fatal("dependencies: empty, want at least the topology's real edges")
	}
	for _, dep := range doc.Dependencies {
		if !seen[dep.From] {
			t.Errorf("dependencies: {from: %q, to: %q} -- %q is not a declared service", dep.From, dep.To, dep.From)
		}
		if !seen[dep.To] {
			t.Errorf("dependencies: {from: %q, to: %q} -- %q is not a declared service", dep.From, dep.To, dep.To)
		}
		switch dep.Kind {
		case "sync", "async", "db", "cache":
		default:
			t.Errorf("dependencies: {from: %q, to: %q} kind = %q, want one of sync/async/db/cache", dep.From, dep.To, dep.Kind)
		}
	}

	// wantDependencies pins AD-12's worked-example edges exactly, the same
	// rigor applied to wantDomainServices above: a dropped edge, a flipped
	// kind, or a duplicate would otherwise still pass every check above
	// (each edge individually still resolves and has a valid kind).
	type edge struct{ from, to, kind string }
	wantDependencies := []edge{
		{"frontend", "catalog", "sync"},
		{"frontend", "checkout", "sync"},
		{"checkout", "orders", "async"},
		{"catalog", "redis", "cache"},
		{"catalog", "postgres-catalog", "db"},
		{"orders", "postgres-orders", "db"},
	}
	gotDependencies := make([]edge, len(doc.Dependencies))
	for i, dep := range doc.Dependencies {
		gotDependencies[i] = edge{dep.From, dep.To, dep.Kind}
	}
	if !reflect.DeepEqual(gotDependencies, wantDependencies) {
		t.Errorf("dependencies = %+v, want %+v (AD-12's worked example, exact order)", gotDependencies, wantDependencies)
	}
}

// prometheusConfigMapShape is the minimal shape needed to pull a rendered
// ConfigMap's embedded prometheus.yml content out of a rendered manifest.
type prometheusConfigMapShape struct {
	Data map[string]string `json:"data"`
}

// prometheusScrapeConfig is the minimal shape of Prometheus's own
// scrape_configs schema needed to check job_name/targets pairing.
type prometheusScrapeConfig struct {
	Global struct {
		ScrapeInterval string `json:"scrape_interval"`
	} `json:"global"`
	ScrapeConfigs []struct {
		JobName       string `json:"job_name"`
		StaticConfigs []struct {
			Targets []string `json:"targets"`
		} `json:"static_configs"`
		KubernetesSDConfigs []struct {
			Role       string `json:"role"`
			Namespaces struct {
				Names []string `json:"names"`
			} `json:"namespaces"`
		} `json:"kubernetes_sd_configs"`
		RelabelConfigs []struct {
			SourceLabels []string `json:"source_labels"`
			Regex        string   `json:"regex"`
			Action       string   `json:"action"`
			TargetLabel  string   `json:"target_label"`
		} `json:"relabel_configs"`
		// Story 3's ingestion allowlist: a per-job keep on __name__,
		// structurally the same schema as relabel_configs but applied to
		// scraped samples rather than discovered targets.
		MetricRelabelConfigs []struct {
			SourceLabels []string `json:"source_labels"`
			Regex        string   `json:"regex"`
			Action       string   `json:"action"`
		} `json:"metric_relabel_configs"`
	} `json:"scrape_configs"`
}

// prometheusAllowlist is the set of metric names Story 3's allowlist keeps,
// as values.yaml declares them -- exactly metricsquery's read set.
// TestLoadEmbeddedChart_PrometheusAllowlistCoversMetricsquery derives the
// read set from metricsquery's own source rather than trusting this list.
var prometheusAllowlist = []string{
	"cloudbench_requests_offered_total",
	"cloudbench_requests_served_total",
	"cloudbench_request_duration_seconds_bucket",
}

// promConfigYAML pulls the embedded prometheus.yml out of the rendered
// prometheus-config.yaml ConfigMap and parses it into the shape above.
func promConfigYAML(t *testing.T, rendered map[string]string) prometheusScrapeConfig {
	t.Helper()

	var cm prometheusConfigMapShape
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, "prometheus-config.yaml")), &cm); err != nil {
		t.Fatalf("unmarshal prometheus-config.yaml: %v", err)
	}
	raw, ok := cm.Data["prometheus.yml"]
	if !ok {
		t.Fatal(`ConfigMap data has no "prometheus.yml" key`)
	}
	var cfg prometheusScrapeConfig
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal embedded prometheus.yml: %v", err)
	}
	return cfg
}

// TestLoadEmbeddedChart_PrometheusScrapeConfig closes the exact gap this
// story exists to prevent: TestLoadEmbeddedChart_RendersWithoutError only
// proves prometheus-config.yaml parses as valid YAML, not that each
// job_name is paired with its own service's host:port -- a swapped or
// misspelled target would otherwise render cleanly and pass every other
// test, silently breaking per-service metric attribution in a live
// Prometheus.
func TestLoadEmbeddedChart_PrometheusScrapeConfig(t *testing.T) {
	cfg := promConfigYAML(t, renderChart(t))

	// Story 4.2: global.scrape_interval must be 5s, not Story 4.1's
	// original 15s -- get_metrics()'s 10s rate()/histogram_quantile window
	// needs at least 2 samples inside it to compute anything, which 15s
	// almost never provides. Story 3 moved the value into
	// prometheus.scrapeIntervalSeconds behind a render-time ceiling, so
	// this assertion now pins that the default still renders today's 5s
	// (the guard only stops a coarser value, it does not pick one).
	if cfg.Global.ScrapeInterval != "5s" {
		t.Errorf("global.scrape_interval = %q, want %q (Story 4.2's 10s query window needs >=2 samples per window)", cfg.Global.ScrapeInterval, "5s")
	}

	wantJobs := []string{"frontend", "catalog", "checkout", "orders"}
	gotJobs := map[string]bool{}
	for _, sc := range cfg.ScrapeConfigs {
		gotJobs[sc.JobName] = true
		if len(sc.StaticConfigs) != 0 {
			t.Errorf("job %q: static_configs = %+v, want none (pod discovery only)", sc.JobName, sc.StaticConfigs)
		}
		if len(sc.KubernetesSDConfigs) != 1 || sc.KubernetesSDConfigs[0].Role != "pod" {
			t.Errorf("job %q: kubernetes_sd_configs = %+v, want exactly one role=pod", sc.JobName, sc.KubernetesSDConfigs)
			continue
		}
		if names := sc.KubernetesSDConfigs[0].Namespaces.Names; len(names) != 1 || names[0] != Namespace {
			t.Errorf("job %q: discovery namespaces = %v, want [%s] only", sc.JobName, names, Namespace)
		}
		keeps := map[string]string{}
		keepCount := 0
		podLabelFromName := false
		for _, rc := range sc.RelabelConfigs {
			if rc.Action == "keep" && len(rc.SourceLabels) == 1 {
				keeps[rc.SourceLabels[0]] = rc.Regex
			}
			if rc.Action == "keep" {
				keepCount++
			}
			if rc.TargetLabel == "pod" && len(rc.SourceLabels) == 1 && rc.SourceLabels[0] == "__meta_kubernetes_pod_name" {
				podLabelFromName = true
			}
		}
		wantKeeps := map[string]string{
			"__meta_kubernetes_pod_label_app_kubernetes_io_name": sc.JobName,
			"__meta_kubernetes_pod_container_port_name":          "http",
			"__meta_kubernetes_pod_phase":                        "Running",
		}
		if !reflect.DeepEqual(keeps, wantKeeps) {
			t.Errorf("job %q: keep rules = %+v, want %+v", sc.JobName, keeps, wantKeeps)
		}
		if keepCount != len(wantKeeps) {
			t.Errorf("job %q: %d keep rules, want exactly %d (no duplicates)", sc.JobName, keepCount, len(wantKeeps))
		}
		if !podLabelFromName {
			t.Errorf("job %q: no relabel of __meta_kubernetes_pod_name into the pod label", sc.JobName)
		}
		// Story 3: every job carries the same ingestion allowlist -- one
		// keep on __name__ listing exactly metricsquery's read set. A job
		// missing it would ingest that service's whole /metrics output
		// (go_*, process_*, promhttp_*), which is the contention this
		// allowlist exists to bound; a job with a different regex would
		// make one service's metrics silently unreadable.
		if len(sc.MetricRelabelConfigs) != 1 {
			t.Errorf("job %q: metric_relabel_configs = %+v, want exactly one keep on __name__", sc.JobName, sc.MetricRelabelConfigs)
			continue
		}
		mrc := sc.MetricRelabelConfigs[0]
		if mrc.Action != "keep" || !reflect.DeepEqual(mrc.SourceLabels, []string{"__name__"}) {
			t.Errorf("job %q: metric_relabel_configs[0] = %+v, want action keep on [__name__]", sc.JobName, mrc)
		}
		if want := strings.Join(prometheusAllowlist, "|"); mrc.Regex != want {
			t.Errorf("job %q: allowlist regex = %q, want %q", sc.JobName, mrc.Regex, want)
		}
	}
	for _, j := range wantJobs {
		if !gotJobs[j] {
			t.Errorf("missing scrape job %q", j)
		}
	}
	if len(cfg.ScrapeConfigs) != len(wantJobs) {
		t.Errorf("scrape_configs has %d jobs, want %d", len(cfg.ScrapeConfigs), len(wantJobs))
	}
}

// TestLoadEmbeddedChart_PrometheusKeepRulesMatchDeployments ties the scrape
// keep rules to the domain Deployments: each pod template must carry
// app.kubernetes.io/name equal to the job name and a container port named
// "http", or discovery silently finds zero targets for that job.
func TestLoadEmbeddedChart_PrometheusKeepRulesMatchDeployments(t *testing.T) {
	rendered := renderChart(t)
	for _, svc := range []string{"frontend", "catalog", "checkout", "orders"} {
		var dep struct {
			Spec struct {
				Template struct {
					Metadata struct {
						Labels map[string]string `json:"labels"`
					} `json:"metadata"`
					Spec struct {
						Containers []struct {
							Ports []struct {
								Name string `json:"name"`
							} `json:"ports"`
						} `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		}
		if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, svc+"-deployment.yaml")), &dep); err != nil {
			t.Fatalf("unmarshal %s-deployment.yaml: %v", svc, err)
		}
		if got := dep.Spec.Template.Metadata.Labels["app.kubernetes.io/name"]; got != svc {
			t.Errorf("%s: pod label app.kubernetes.io/name = %q, want %q", svc, got, svc)
		}
		httpPorts := 0
		for _, c := range dep.Spec.Template.Spec.Containers {
			for _, port := range c.Ports {
				if port.Name == "http" {
					httpPorts++
				}
			}
		}
		if httpPorts != 1 {
			t.Errorf("%s: %d container ports named http, want exactly 1 (one target per pod)", svc, httpPorts)
		}
	}
}

// TestLoadEmbeddedChart_PrometheusPodDiscoveryRBAC guards that Prometheus
// runs under its own ServiceAccount, bound to a namespaced Role limited to
// reading pods (no ClusterRole).
func TestLoadEmbeddedChart_PrometheusPodDiscoveryRBAC(t *testing.T) {
	rendered := renderChart(t)

	var dep deploymentServiceAccountShape
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, "prometheus-deployment.yaml")), &dep); err != nil {
		t.Fatalf("unmarshal prometheus-deployment.yaml: %v", err)
	}
	if dep.Spec.Template.Spec.ServiceAccountName != "prometheus" {
		t.Errorf("serviceAccountName = %q, want prometheus", dep.Spec.Template.Spec.ServiceAccountName)
	}

	var binding rbacSubjectShape
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, "prometheus-rolebinding.yaml")), &binding); err != nil {
		t.Fatalf("unmarshal prometheus-rolebinding.yaml: %v", err)
	}
	if binding.RoleRef.Kind != "Role" || binding.RoleRef.Name != "prometheus" {
		t.Errorf("roleRef = %+v, want {Kind:Role Name:prometheus}", binding.RoleRef)
	}
	if len(binding.Subjects) != 1 || binding.Subjects[0].Kind != "ServiceAccount" || binding.Subjects[0].Name != "prometheus" || binding.Subjects[0].Namespace != Namespace {
		t.Errorf("subjects = %+v, want one ServiceAccount prometheus in %s", binding.Subjects, Namespace)
	}

	var sa struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
	}
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, "prometheus-serviceaccount.yaml")), &sa); err != nil {
		t.Fatalf("unmarshal prometheus-serviceaccount.yaml: %v", err)
	}
	if sa.Metadata.Name != "prometheus" {
		t.Errorf("ServiceAccount name = %q, want prometheus", sa.Metadata.Name)
	}

	var role struct {
		Kind     string `json:"kind"`
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Rules []struct {
			APIGroups []string `json:"apiGroups"`
			Resources []string `json:"resources"`
			Verbs     []string `json:"verbs"`
		} `json:"rules"`
	}
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, "prometheus-role.yaml")), &role); err != nil {
		t.Fatalf("unmarshal prometheus-role.yaml: %v", err)
	}
	if role.Kind != "Role" || role.Metadata.Name != binding.RoleRef.Name || role.Metadata.Namespace != Namespace {
		t.Errorf("role = %+v, want namespaced Role %q in %s", role, binding.RoleRef.Name, Namespace)
	}
	if len(role.Rules) != 1 {
		t.Fatalf("rules = %+v, want exactly one (pods only)", role.Rules)
	}
	r := role.Rules[0]
	if !reflect.DeepEqual(r.APIGroups, []string{""}) || !reflect.DeepEqual(r.Resources, []string{"pods"}) || !reflect.DeepEqual(r.Verbs, []string{"get", "list", "watch"}) {
		t.Errorf("rule = %+v, want core/pods get,list,watch", r)
	}
}

// prometheusDeploymentShape is the minimal shape needed to check the three
// things Story 3 renders from values onto Prometheus's own Deployment: the
// container's resource requests/limits, its args (the retention flag), and
// the pod template's checksum/config annotation.
type prometheusDeploymentShape struct {
	Spec struct {
		Template struct {
			Metadata struct {
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
			Spec struct {
				Containers []struct {
					Args      []string `json:"args"`
					Resources struct {
						Requests map[string]string `json:"requests"`
						Limits   map[string]string `json:"limits"`
					} `json:"resources"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

// prometheusDeployment parses the rendered prometheus-deployment.yaml and
// returns its single container alongside the pod template's annotations.
func prometheusDeployment(t *testing.T, rendered map[string]string) prometheusDeploymentShape {
	t.Helper()

	var dep prometheusDeploymentShape
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, "prometheus-deployment.yaml")), &dep); err != nil {
		t.Fatalf("unmarshal prometheus-deployment.yaml: %v", err)
	}
	if len(dep.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("prometheus containers = %d, want 1", len(dep.Spec.Template.Spec.Containers))
	}
	return dep
}

// TestLoadEmbeddedChart_PrometheusBoundsFromValues pins the three bounds
// Story 3 puts on Prometheus (CAP-7): CPU/memory requests and limits, a
// TSDB retention bound, and a scrape interval -- all rendered from
// values.yaml rather than written into the template. Before this, Prometheus
// ran with no resource bound and no retention bound at all on the same
// single machine as the application it measures (AD-11), so its contention
// was neither bounded nor visible. The figures are deliberately pinned
// here: they are a marked placeholder (request equals limit, like the
// domain services in Story 2) and a change to them should be a deliberate
// edit with a measurement behind it, not a drive-by.
func TestLoadEmbeddedChart_PrometheusBoundsFromValues(t *testing.T) {
	dep := prometheusDeployment(t, renderChart(t))
	c := dep.Spec.Template.Spec.Containers[0]

	want := map[string]string{"cpu": "500m", "memory": "512Mi"}
	for label, got := range map[string]map[string]string{"requests": c.Resources.Requests, "limits": c.Resources.Limits} {
		if !reflect.DeepEqual(got, want) {
			t.Errorf("prometheus %s = %v, want %v (values.yaml placeholder)", label, got, want)
		}
	}

	// Time-only retention, per this chart's AD-11 minimalism -- no
	// --storage.tsdb.retention.size, so a size flag appearing here is as
	// much a regression as the time flag disappearing.
	wantArgs := []string{
		"--config.file=/etc/prometheus/prometheus.yml",
		"--storage.tsdb.retention.time=1h",
	}
	if !reflect.DeepEqual(c.Args, wantArgs) {
		t.Errorf("prometheus args = %v, want %v", c.Args, wantArgs)
	}

	// And the same three bounds must actually follow their values, not just
	// happen to match the defaults -- a template with the figures hard-coded
	// would pass every assertion above.
	overridden := renderChartWithValues(t, func(vals map[string]any) {
		prom := prometheusValues(t, vals)
		prom["retentionTime"] = "15m"
		prom["resources"] = map[string]any{
			"requests": map[string]any{"cpu": "111m", "memory": "111Mi"},
			"limits":   map[string]any{"cpu": "222m", "memory": "222Mi"},
		}
	})
	oc := prometheusDeployment(t, overridden).Spec.Template.Spec.Containers[0]
	if got := map[string]string{"cpu": "111m", "memory": "111Mi"}; !reflect.DeepEqual(oc.Resources.Requests, got) {
		t.Errorf("overridden requests = %v, want %v", oc.Resources.Requests, got)
	}
	if got := map[string]string{"cpu": "222m", "memory": "222Mi"}; !reflect.DeepEqual(oc.Resources.Limits, got) {
		t.Errorf("overridden limits = %v, want %v", oc.Resources.Limits, got)
	}
	if !slices.Contains(oc.Args, "--storage.tsdb.retention.time=15m") {
		t.Errorf("overridden args = %v, want --storage.tsdb.retention.time=15m", oc.Args)
	}
}

// prometheusValues returns the chart's prometheus values block, for a
// renderChartWithValues mutator.
func prometheusValues(t *testing.T, vals map[string]any) map[string]any {
	t.Helper()
	prom, ok := vals["prometheus"].(map[string]any)
	if !ok {
		t.Fatalf("values[\"prometheus\"] is %T, want map", vals["prometheus"])
	}
	return prom
}

// TestLoadEmbeddedChart_PrometheusResourcesOverrideIsIsolated guards the
// blast radius of Prometheus's new resources block: overriding it must not
// move the four domain services' own figures (Story 2). Their defaults are
// different from Prometheus's, but a template reading the wrong values path
// is exactly the mistake identical-looking resource blocks invite, and
// nothing else in the suite would catch it.
func TestLoadEmbeddedChart_PrometheusResourcesOverrideIsIsolated(t *testing.T) {
	base := renderChart(t)
	rendered := renderChartWithValues(t, func(vals map[string]any) {
		prom := prometheusValues(t, vals)
		res, ok := prom["resources"].(map[string]any)
		if !ok {
			t.Fatalf("values[\"prometheus\"].resources is %T, want map", prom["resources"])
		}
		limits, ok := res["limits"].(map[string]any)
		if !ok {
			t.Fatalf("values[\"prometheus\"].resources.limits is %T, want map", res["limits"])
		}
		limits["cpu"] = "1"
	})

	if got := prometheusDeployment(t, rendered).Spec.Template.Spec.Containers[0].Resources.Limits["cpu"]; got != "1" {
		t.Errorf("prometheus limits.cpu = %q, want %q", got, "1")
	}
	for _, svc := range []string{"frontend", "catalog", "checkout", "orders"} {
		gotReq, gotLim := domainResources(t, rendered, svc)
		wantReq, wantLim := domainResources(t, base, svc)
		if !reflect.DeepEqual(gotReq, wantReq) || !reflect.DeepEqual(gotLim, wantLim) {
			t.Errorf("%s requests/limits = %v/%v after a prometheus-only override, want %v/%v", svc, gotReq, gotLim, wantReq, wantLim)
		}
	}
}

// TestLoadEmbeddedChart_PrometheusScrapeIntervalOverride proves the interval
// really comes from values (the default-render assertion in
// TestLoadEmbeddedChart_PrometheusScrapeConfig cannot distinguish a value
// from a literal 5s) and that a finer interval is allowed -- the guard below
// exists to stop a coarser one, not to freeze the value.
func TestLoadEmbeddedChart_PrometheusScrapeIntervalOverride(t *testing.T) {
	rendered := renderChartWithValues(t, func(vals map[string]any) {
		prometheusValues(t, vals)["scrapeIntervalSeconds"] = 3
	})
	if got := promConfigYAML(t, rendered).Global.ScrapeInterval; got != "3s" {
		t.Errorf("global.scrape_interval = %q, want %q", got, "3s")
	}
}

// TestLoadEmbeddedChart_PrometheusScrapeIntervalGuard is the point of Story
// 3: the scrape interval is not a free choice. metricsquery queries a
// rolling 10s window with rate()/histogram_quantile, which need at least 2
// samples inside it, so an interval above half that window makes every RED
// value read zero -- the exact bug Story 4.2 had to fix once already, and
// which moving 5s out of the template into an operator-settable value would
// otherwise make easy to reintroduce. The render must fail, loudly and
// naming the window, rather than clamp: a silently clamped interval is
// indistinguishable from a respected one.
func TestLoadEmbeddedChart_PrometheusScrapeIntervalGuard(t *testing.T) {
	cases := []struct {
		name  string
		value any
	}{
		{"above the window/2 ceiling", 15},
		{"exactly 1 above the ceiling", 6},
		{"not positive", 0},
		{"negative", -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				prometheusValues(t, vals)["scrapeIntervalSeconds"] = tc.value
			})
			if !strings.Contains(err.Error(), "10s window") {
				t.Errorf("render error = %v, want it to name the 10s window metricsquery queries", err)
			}
			if !strings.Contains(err.Error(), "scrapeIntervalSeconds") {
				t.Errorf("render error = %v, want it to name the offending value", err)
			}
			// Helm reports a `fail` against whichever template was
			// rendering when it fired, which for this guard is usually
			// prometheus-deployment.yaml's checksum/config include -- a
			// file with no guard in it. The message has to name the file
			// that does, or the error sends the operator to the wrong one.
			if !strings.Contains(err.Error(), "prometheus-config.yaml") {
				t.Errorf("render error = %v, want it to name templates/prometheus-config.yaml, the file holding the guard", err)
			}
		})
	}
}

// TestLoadEmbeddedChart_PrometheusAllowlistOverride proves the allowlist is
// genuinely rendered from values and reaches every job: a template with the
// three names written into `regex:` passes every other assertion in this
// file, since the default values are those same three names. The override
// adds a fourth name and reorders the list, so a hard-coded regex, a
// partially-updated set of jobs, or a template that sorted or rewrote the
// entries all fail here.
func TestLoadEmbeddedChart_PrometheusAllowlistOverride(t *testing.T) {
	// Still a superset of metricsquery's read set, or the template's own
	// guard (tested below) would reject it before this could assert
	// anything.
	want := []string{
		"cloudbench_request_duration_seconds_bucket",
		"cloudbench_requests_served_total",
		"cloudbench_requests_offered_total",
		"cloudbench_extra_series_total",
	}
	rendered := renderChartWithValues(t, func(vals map[string]any) {
		entries := make([]any, len(want))
		for i, name := range want {
			entries[i] = name
		}
		prometheusValues(t, vals)["metricAllowlist"] = entries
	})

	cfg := promConfigYAML(t, rendered)
	if len(cfg.ScrapeConfigs) != 4 {
		t.Fatalf("scrape_configs = %d jobs, want 4", len(cfg.ScrapeConfigs))
	}
	for _, sc := range cfg.ScrapeConfigs {
		if len(sc.MetricRelabelConfigs) != 1 {
			t.Errorf("job %q: metric_relabel_configs = %+v, want exactly one", sc.JobName, sc.MetricRelabelConfigs)
			continue
		}
		if got, wantRegex := sc.MetricRelabelConfigs[0].Regex, strings.Join(want, "|"); got != wantRegex {
			t.Errorf("job %q: allowlist regex = %q, want %q", sc.JobName, got, wantRegex)
		}
	}
}

// TestLoadEmbeddedChart_PrometheusAllowlistGuard covers the ways an
// allowlist can be set and still defeat its own purpose, each of which
// renders cleanly without a guard. An empty list, or an empty entry, makes
// the joined regex match no name at all (it is anchored), so every series
// is dropped and get_metrics reads zeros. A pattern entry such as `.*` goes
// the other way and restores exactly the unbounded ingestion the allowlist
// exists to bound. Dropping one of metricsquery's own series is the quietest
// of the three: five of the six RED values still read correctly.
func TestLoadEmbeddedChart_PrometheusAllowlistGuard(t *testing.T) {
	full := []string{
		"cloudbench_requests_offered_total",
		"cloudbench_requests_served_total",
		"cloudbench_request_duration_seconds_bucket",
	}
	cases := []struct {
		name  string
		value []string
	}{
		{"empty list", nil},
		{"empty entry", []string{"cloudbench_requests_offered_total", "cloudbench_requests_served_total", "cloudbench_request_duration_seconds_bucket", ""}},
		{"match-everything pattern", []string{"cloudbench_requests_offered_total", "cloudbench_requests_served_total", "cloudbench_request_duration_seconds_bucket", ".*"}},
		{"alternation pattern", []string{"cloudbench_requests_offered_total", "cloudbench_requests_served_total", "cloudbench_request_duration_seconds_bucket", "go_.*"}},
		{"missing the histogram series", full[:2]},
		{"missing the served counter", []string{full[0], full[2]}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				entries := make([]any, len(tc.value))
				for i, name := range tc.value {
					entries[i] = name
				}
				prometheusValues(t, vals)["metricAllowlist"] = entries
			})
			if !strings.Contains(err.Error(), "metricAllowlist") {
				t.Errorf("render error = %v, want it to name metricAllowlist", err)
			}
			if !strings.Contains(err.Error(), "prometheus-config.yaml") {
				t.Errorf("render error = %v, want it to name templates/prometheus-config.yaml, the file holding the guard", err)
			}
		})
	}
}

// TestLoadEmbeddedChart_PrometheusRetentionGuard covers retentionTime, whose
// wrong value has no render-time symptom at all otherwise: the string goes
// straight to --storage.tsdb.retention.time, Prometheus's flag parser
// rejects it, and the pod CrashLoopBackOffs after a successful rollout --
// which is why this value is validated at render time even though the flag
// it feeds is rendered in prometheus-deployment.yaml, not in the file
// holding the guard.
func TestLoadEmbeddedChart_PrometheusRetentionGuard(t *testing.T) {
	cases := []struct {
		name  string
		value any
	}{
		{"bare number as a string", "30"},
		{"bare number", 30},
		{"empty", ""},
		{"unparseable", "bogus"},
		{"unit without a count", "h"},
		{"unknown unit", "1x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				prometheusValues(t, vals)["retentionTime"] = tc.value
			})
			if !strings.Contains(err.Error(), "retentionTime") {
				t.Errorf("render error = %v, want it to name retentionTime", err)
			}
			if !strings.Contains(err.Error(), "prometheus-config.yaml") {
				t.Errorf("render error = %v, want it to name templates/prometheus-config.yaml, the file holding the guard", err)
			}
		})
	}

	// And a valid duration other than the default must still render, or the
	// guard would be pinning the default rather than validating the value.
	rendered := renderChartWithValues(t, func(vals map[string]any) {
		prometheusValues(t, vals)["retentionTime"] = "30m"
	})
	args := prometheusDeployment(t, rendered).Spec.Template.Spec.Containers[0].Args
	if !slices.Contains(args, "--storage.tsdb.retention.time=30m") {
		t.Errorf("prometheus args = %v, want --storage.tsdb.retention.time=30m", args)
	}
}

// stripLineComments removes // comment text from Go source, leaving the
// code. Deliberately crude -- it does not understand a // inside a string
// literal, which neither metricsquery's queries nor any realistic addition
// to them contains, and erring toward dropping too much would only ever
// relax the check below rather than fail it spuriously.
func stripLineComments(src string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(src, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// TestLoadEmbeddedChart_PrometheusAllowlistCoversMetricsquery is the
// allowlist's own safety net, and deliberately does not trust
// prometheusAllowlist: it reads every metric name metricsquery's own source
// mentions and requires the chart to keep each one. metricsquery is the only
// package that reads Prometheus, so its source is the complete read set --
// an allowlist that dropped one of its series would leave get_metrics
// returning zeros against a live cluster while every chart-render assertion
// above still passed. The coupling runs the right way round: adding a query
// to metricsquery fails this test until the series is allowlisted.
func TestLoadEmbeddedChart_PrometheusAllowlistCoversMetricsquery(t *testing.T) {
	dir := filepath.Join("..", "metricsquery")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	// Non-test sources only: a _test.go file names series it feeds to a
	// fake, which Prometheus never scrapes.
	namePattern := regexp.MustCompile(`cloudbench_[a-zA-Z0-9_]+`)
	read := map[string]bool{}
	scanned := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", e.Name(), err)
		}
		// Strip // comment text first: this package's own prose names
		// these series (window's doc comment, the Design Notes), and a
		// documentation-only edit there must not fail a chart test in
		// another package. Only code -- the query format strings -- counts
		// as a read.
		for _, m := range namePattern.FindAllString(stripLineComments(string(src)), -1) {
			read[m] = true
		}
		scanned++
	}
	if scanned == 0 {
		t.Fatalf("scanned no metricsquery source files in %s -- the package moved, and this test is no longer checking anything", dir)
	}
	if len(read) == 0 {
		t.Fatalf("found no cloudbench_* metric names in %s -- the queries moved, and this test is no longer checking anything", dir)
	}

	cfg := promConfigYAML(t, renderChart(t))
	if len(cfg.ScrapeConfigs) == 0 {
		t.Fatal("no scrape_configs rendered")
	}
	for _, sc := range cfg.ScrapeConfigs {
		if len(sc.MetricRelabelConfigs) != 1 {
			t.Fatalf("job %q: metric_relabel_configs = %+v, want exactly one", sc.JobName, sc.MetricRelabelConfigs)
		}
		kept := map[string]bool{}
		for _, name := range strings.Split(sc.MetricRelabelConfigs[0].Regex, "|") {
			kept[name] = true
		}
		for name := range read {
			if !kept[name] {
				t.Errorf("job %q: allowlist %q does not keep %q, which metricsquery reads", sc.JobName, sc.MetricRelabelConfigs[0].Regex, name)
			}
		}
		// The allowlist is a bound, so it must not grow silently either:
		// anything kept beyond metricsquery's read set is ingested series
		// nothing queries.
		for name := range kept {
			if !read[name] {
				t.Errorf("job %q: allowlist keeps %q, which metricsquery never reads", sc.JobName, name)
			}
		}
	}
}

// TestLoadEmbeddedChart_PrometheusConfigChecksumAnnotation guards the
// silent-no-op this chart's Prometheus shipped with (deferred-work.md,
// Story 4.1): Prometheus reads its config file once at startup and this
// chart runs no config reloader, so a `helm upgrade` that changes only the
// ConfigMap leaves the pod template byte-identical, nothing rolls, and the
// new scrape interval or allowlist never takes effect. Now that both are
// operator-settable values, a config change that doesn't reach Prometheus
// is a value that lies. The annotation must be derived from the rendered
// config, not just present: a constant would roll nothing.
func TestLoadEmbeddedChart_PrometheusConfigChecksumAnnotation(t *testing.T) {
	base := renderChart(t)
	got := prometheusDeployment(t, base).Spec.Template.Metadata.Annotations["checksum/config"]
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(findRenderedFile(t, base, "prometheus-config.yaml"))))
	if got != want {
		t.Errorf("checksum/config = %q, want %q (sha256 of the rendered prometheus-config.yaml)", got, want)
	}

	// A config-only change must move it, which is the behaviour the
	// annotation exists for.
	changed := renderChartWithValues(t, func(vals map[string]any) {
		prometheusValues(t, vals)["scrapeIntervalSeconds"] = 2
	})
	after := prometheusDeployment(t, changed).Spec.Template.Metadata.Annotations["checksum/config"]
	if after == got {
		t.Errorf("checksum/config = %q both before and after a scrape-config change, so a config-only upgrade would not roll the pod", got)
	}
	if wantAfter := fmt.Sprintf("%x", sha256.Sum256([]byte(findRenderedFile(t, changed, "prometheus-config.yaml")))); after != wantAfter {
		t.Errorf("checksum/config = %q after the change, want %q", after, wantAfter)
	}
}

// deploymentServiceAccountShape pulls serviceAccountName out of a rendered
// Deployment.
type deploymentServiceAccountShape struct {
	Spec struct {
		Template struct {
			Spec struct {
				ServiceAccountName string `json:"serviceAccountName"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

// metricsServerDeploymentShape is the minimal shape needed to pull
// metrics-server's own ServiceAccount name and its container args out of
// its rendered Deployment manifest.
type metricsServerDeploymentShape struct {
	Spec struct {
		Template struct {
			Spec struct {
				ServiceAccountName string `json:"serviceAccountName"`
				Containers         []struct {
					Args []string `json:"args"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

// TestLoadEmbeddedChart_MetricsServerFlags guards the exact bug the spec's
// Design Notes call out: without both --kubelet-insecure-tls and
// --kubelet-preferred-address-types=InternalIP, metrics-server's
// Deployment runs and looks healthy but never reports Ready against a
// kind/k3d cluster (AD-11) -- a well-known, easy-to-miss failure mode with
// no obvious error pointing at the cause. It also pins the ServiceAccount
// wiring (metrics-server-serviceaccount.yaml) actually being used by the
// Deployment, not just rendered as an orphaned object.
func TestLoadEmbeddedChart_MetricsServerFlags(t *testing.T) {
	rendered := renderChart(t)
	content := findRenderedFile(t, rendered, "metrics-server-deployment.yaml")

	var dep metricsServerDeploymentShape
	if err := yaml.Unmarshal([]byte(content), &dep); err != nil {
		t.Fatalf("unmarshal metrics-server-deployment.yaml: %v", err)
	}
	if dep.Spec.Template.Spec.ServiceAccountName != "metrics-server" {
		t.Errorf("serviceAccountName = %q, want %q", dep.Spec.Template.Spec.ServiceAccountName, "metrics-server")
	}
	if len(dep.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("containers = %d, want 1", len(dep.Spec.Template.Spec.Containers))
	}

	args := dep.Spec.Template.Spec.Containers[0].Args
	for _, want := range []string{"--kubelet-insecure-tls", "--kubelet-preferred-address-types=InternalIP"} {
		found := false
		for _, a := range args {
			if a == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("metrics-server args = %v, want it to contain %q (AD-11: without it, metrics-server never reports Ready on kind/k3d)", args, want)
		}
	}
}

// rbacSubjectShape is the minimal shape needed to pull a rendered
// ClusterRoleBinding/RoleBinding's roleRef and subjects out of its
// manifest.
type rbacSubjectShape struct {
	RoleRef struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"roleRef"`
	Subjects []struct {
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"subjects"`
}

// TestLoadEmbeddedChart_MetricsServerRBACWiring guards the specific
// referential wiring this story's RBAC exists for -- a syntactically valid
// but mis-wired binding (wrong roleRef name, wrong subject namespace)
// would still pass every other chart test (they never look inside a
// binding's own roleRef/subjects), yet silently leave metrics-server (or
// control-plane's own get_resource_usage() call) unable to authenticate
// against a live cluster.
func TestLoadEmbeddedChart_MetricsServerRBACWiring(t *testing.T) {
	rendered := renderChart(t)

	cases := []struct {
		fileSuffix    string
		wantRoleKind  string
		wantRoleName  string
		wantSAName    string
		wantNamespace string
	}{
		{"metrics-server-clusterrolebinding.yaml", "ClusterRole", "system:metrics-server", "metrics-server", Namespace},
		{"metrics-server-auth-delegator-clusterrolebinding.yaml", "ClusterRole", "system:auth-delegator", "metrics-server", Namespace},
		{"metrics-server-controlplane-clusterrolebinding.yaml", "ClusterRole", "system:aggregated-metrics-reader", "control-plane", Namespace},
		{"metrics-server-rolebinding.yaml", "Role", "extension-apiserver-authentication-reader", "metrics-server", Namespace},
	}
	for _, tc := range cases {
		content := findRenderedFile(t, rendered, tc.fileSuffix)

		var binding rbacSubjectShape
		if err := yaml.Unmarshal([]byte(content), &binding); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.fileSuffix, err)
		}
		if binding.RoleRef.Kind != tc.wantRoleKind || binding.RoleRef.Name != tc.wantRoleName {
			t.Errorf("%s: roleRef = %+v, want {Kind:%s Name:%s}", tc.fileSuffix, binding.RoleRef, tc.wantRoleKind, tc.wantRoleName)
		}
		if len(binding.Subjects) != 1 {
			t.Fatalf("%s: subjects = %d, want exactly 1", tc.fileSuffix, len(binding.Subjects))
		}
		if binding.Subjects[0].Kind != "ServiceAccount" || binding.Subjects[0].Name != tc.wantSAName || binding.Subjects[0].Namespace != tc.wantNamespace {
			t.Errorf("%s: subjects[0] = %+v, want {Kind:ServiceAccount Name:%s Namespace:%s}", tc.fileSuffix, binding.Subjects[0], tc.wantSAName, tc.wantNamespace)
		}
	}
}

// TestLoadEmbeddedChart_ControlPlaneRunsAsDedicatedServiceAccount ties
// metrics-server-controlplane-clusterrolebinding.yaml's "control-plane"
// subject (asserted above) to control-plane's actual runtime identity, not
// just an assumption in a comment: control-plane-deployment.yaml must set
// serviceAccountName to "control-plane" (control-plane-serviceaccount.yaml),
// not this namespace's shared "default" -- which every other pod in this
// chart also runs as, per retrospective Finding D (epic-4-retro-2026-09-18.md):
// binding the grant to "default" would leak "system:aggregated-metrics-reader"
// to frontend/catalog/checkout/orders and the datastore StatefulSets too.
// Without this test, a future edit reverting to no serviceAccountName (or
// to some other name) -- without updating the binding -- would silently
// either break get_resource_usage() against a real RBAC-enforced cluster
// or reopen the scope leak, with every other chart test (including
// MetricsServerRBACWiring above) still green.
func TestLoadEmbeddedChart_ControlPlaneRunsAsDedicatedServiceAccount(t *testing.T) {
	rendered := renderChart(t)
	content := findRenderedFile(t, rendered, "control-plane-deployment.yaml")

	var dep metricsServerDeploymentShape
	if err := yaml.Unmarshal([]byte(content), &dep); err != nil {
		t.Fatalf("unmarshal control-plane-deployment.yaml: %v", err)
	}
	if dep.Spec.Template.Spec.ServiceAccountName != "control-plane" {
		t.Errorf("serviceAccountName = %q, want %q (metrics-server-controlplane-clusterrolebinding.yaml's subject assumes this)", dep.Spec.Template.Spec.ServiceAccountName, "control-plane")
	}
}

// TestLoadEmbeddedChart_APIServiceTargetsMetricsServerService pins the
// APIService's own service pointer -- the aggregation layer routes every
// v1beta1.metrics.k8s.io request through exactly this Service/port, so a
// wrong name/namespace/port here would leave get_resource_usage() unable
// to reach metrics-server at all, even with every RBAC binding correct.
func TestLoadEmbeddedChart_APIServiceTargetsMetricsServerService(t *testing.T) {
	rendered := renderChart(t)
	content := findRenderedFile(t, rendered, "metrics-server-apiservice.yaml")

	type apiServiceShape struct {
		Spec struct {
			Group   string `json:"group"`
			Version string `json:"version"`
			Service struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
				Port      int    `json:"port"`
			} `json:"service"`
			InsecureSkipTLSVerify bool `json:"insecureSkipTLSVerify"`
		} `json:"spec"`
	}
	var apiSvc apiServiceShape
	if err := yaml.Unmarshal([]byte(content), &apiSvc); err != nil {
		t.Fatalf("unmarshal metrics-server-apiservice.yaml: %v", err)
	}
	if apiSvc.Spec.Group != "metrics.k8s.io" || apiSvc.Spec.Version != "v1beta1" {
		t.Errorf("group/version = %s/%s, want metrics.k8s.io/v1beta1", apiSvc.Spec.Group, apiSvc.Spec.Version)
	}
	if apiSvc.Spec.Service.Name != "metrics-server" || apiSvc.Spec.Service.Namespace != Namespace {
		t.Errorf("service = %+v, want {Name:metrics-server Namespace:%s}", apiSvc.Spec.Service, Namespace)
	}
	if apiSvc.Spec.Service.Port != 4443 {
		t.Errorf("service.port = %d, want 4443", apiSvc.Spec.Service.Port)
	}
	if !apiSvc.Spec.InsecureSkipTLSVerify {
		t.Error("insecureSkipTLSVerify = false, want true (AD-11: kind/k3d's cert trust chain isn't set up for a real CA here)")
	}
}

// faultDaemonDaemonSetShape is the minimal shape needed to pull
// fault-daemon's own hostPID/privileged flags, container args, volume
// mount, and ServiceAccount wiring out of its rendered DaemonSet manifest.
type faultDaemonDaemonSetShape struct {
	Spec struct {
		Template struct {
			Spec struct {
				ServiceAccountName string `json:"serviceAccountName"`
				HostPID            bool   `json:"hostPID"`
				Containers         []struct {
					Args            []string `json:"args"`
					SecurityContext struct {
						Privileged bool `json:"privileged"`
					} `json:"securityContext"`
					VolumeMounts []struct {
						Name      string `json:"name"`
						MountPath string `json:"mountPath"`
						ReadOnly  bool   `json:"readOnly"`
					} `json:"volumeMounts"`
				} `json:"containers"`
				Volumes []struct {
					Name     string `json:"name"`
					HostPath struct {
						Path string `json:"path"`
					} `json:"hostPath"`
				} `json:"volumes"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

// TestLoadEmbeddedChart_FaultDaemonSecurityPosture pins this chart's first
// privileged/hostPID workload (spec-6-1's Design Notes: "Security posture,
// named explicitly") -- a regression here (privileged silently dropped, or
// hostPID left unset) would leave nsenter unable to reach
// /proc/<pid>/ns/net for a PID resolved from the *host's* own PID
// namespace, breaking every network-namespace fault type without an
// obvious error pointing at the cause (mirrors
// TestLoadEmbeddedChart_MetricsServerFlags' own rationale for pinning
// easy-to-silently-drop flags). It also confirms the containerd socket is
// mounted read-only, and that fault-daemon runs under its own dedicated
// ServiceAccount rather than "default" (retrospective Finding D's
// established convention).
func TestLoadEmbeddedChart_FaultDaemonSecurityPosture(t *testing.T) {
	rendered := renderChart(t)
	content := findRenderedFile(t, rendered, "fault-daemon-daemonset.yaml")

	var ds faultDaemonDaemonSetShape
	if err := yaml.Unmarshal([]byte(content), &ds); err != nil {
		t.Fatalf("unmarshal fault-daemon-daemonset.yaml: %v", err)
	}

	if ds.Spec.Template.Spec.ServiceAccountName != "fault-daemon" {
		t.Errorf("serviceAccountName = %q, want %q", ds.Spec.Template.Spec.ServiceAccountName, "fault-daemon")
	}
	if !ds.Spec.Template.Spec.HostPID {
		t.Error("hostPID = false, want true (AD-5: nsenter needs the host's own PID namespace to resolve /proc/<pid>)")
	}
	if len(ds.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("containers = %d, want 1", len(ds.Spec.Template.Spec.Containers))
	}
	c := ds.Spec.Template.Spec.Containers[0]
	if !c.SecurityContext.Privileged {
		t.Error("securityContext.privileged = false, want true (required for nsenter/tc/iptables to reconfigure another process's network namespace)")
	}

	// --latency-delay joined this list when AD-14's configurable delay
	// stopped being a constant compiled into the binary; the value itself,
	// and the bound that refuses an unsafe one, are covered in
	// fault_chart_test.go.
	wantArgs := []string{"--addr", ":8090", "--cri-socket", "unix:///run/containerd/containerd.sock", "--latency-delay", "100ms"}
	if !reflect.DeepEqual(c.Args, wantArgs) {
		t.Errorf("args = %v, want %v", c.Args, wantArgs)
	}

	if len(c.VolumeMounts) != 1 || c.VolumeMounts[0].MountPath != "/run/containerd/containerd.sock" || !c.VolumeMounts[0].ReadOnly {
		t.Errorf("volumeMounts = %+v, want exactly one read-only mount at /run/containerd/containerd.sock", c.VolumeMounts)
	}
	if len(ds.Spec.Template.Spec.Volumes) != 1 || ds.Spec.Template.Spec.Volumes[0].HostPath.Path != "/run/containerd/containerd.sock" {
		t.Errorf("volumes = %+v, want exactly one hostPath volume at /run/containerd/containerd.sock", ds.Spec.Template.Spec.Volumes)
	}
}

// TestLoadEmbeddedChart_OnlyFaultDaemonIsPrivileged guards against
// privileged/hostPID becoming a silently-copied precedent instead of the
// deliberate, narrow, one-component exception spec-6-1 intends: every
// other Deployment/StatefulSet/DaemonSet in this chart must stay
// unprivileged and outside the host's PID namespace.
func TestLoadEmbeddedChart_OnlyFaultDaemonIsPrivileged(t *testing.T) {
	rendered := renderChart(t)

	type podSpecShape struct {
		Kind     string `json:"kind"`
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Spec struct {
			Template struct {
				Spec struct {
					HostPID    bool `json:"hostPID"`
					Containers []struct {
						SecurityContext struct {
							Privileged bool `json:"privileged"`
						} `json:"securityContext"`
					} `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
	}

	for name, content := range rendered {
		if strings.TrimSpace(content) == "" {
			continue
		}
		if strings.HasSuffix(name, "fault-daemon-daemonset.yaml") {
			continue // the one deliberate exception, asserted above
		}

		var shape podSpecShape
		if err := yaml.Unmarshal([]byte(content), &shape); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}
		if shape.Kind != "Deployment" && shape.Kind != "StatefulSet" && shape.Kind != "DaemonSet" {
			continue
		}
		if shape.Spec.Template.Spec.HostPID {
			t.Errorf("%s: hostPID = true, want false -- only fault-daemon-daemonset.yaml may set this", name)
		}
		for _, c := range shape.Spec.Template.Spec.Containers {
			if c.SecurityContext.Privileged {
				t.Errorf("%s: a container has securityContext.privileged = true, want false -- only fault-daemon-daemonset.yaml may set this", name)
			}
		}
	}
}

// TestLoadEmbeddedChart_ControlPlaneFaultRBACWiring mirrors
// TestLoadEmbeddedChart_MetricsServerRBACWiring's own rationale for
// Story 6.1's RBAC extension: a syntactically valid but mis-wired binding
// would still pass every other chart test, yet silently leave
// control-plane unable to resolve a target's pod set or add a cpu-stress
// ephemeral container against a live RBAC-enforced cluster.
func TestLoadEmbeddedChart_ControlPlaneFaultRBACWiring(t *testing.T) {
	rendered := renderChart(t)
	content := findRenderedFile(t, rendered, "control-plane-fault-rolebinding.yaml")

	var binding rbacSubjectShape
	if err := yaml.Unmarshal([]byte(content), &binding); err != nil {
		t.Fatalf("unmarshal control-plane-fault-rolebinding.yaml: %v", err)
	}
	if binding.RoleRef.Kind != "Role" || binding.RoleRef.Name != "control-plane-fault" {
		t.Errorf("roleRef = %+v, want {Kind:Role Name:control-plane-fault}", binding.RoleRef)
	}
	if len(binding.Subjects) != 1 {
		t.Fatalf("subjects = %d, want exactly 1", len(binding.Subjects))
	}
	if binding.Subjects[0].Kind != "ServiceAccount" || binding.Subjects[0].Name != "control-plane" || binding.Subjects[0].Namespace != Namespace {
		t.Errorf("subjects[0] = %+v, want {Kind:ServiceAccount Name:control-plane Namespace:%s}", binding.Subjects[0], Namespace)
	}

	roleContent := findRenderedFile(t, rendered, "control-plane-fault-role.yaml")
	type roleRule struct {
		APIGroups []string `json:"apiGroups"`
		Resources []string `json:"resources"`
		Verbs     []string `json:"verbs"`
	}
	type roleShape struct {
		Rules []roleRule `json:"rules"`
	}
	var role roleShape
	if err := yaml.Unmarshal([]byte(roleContent), &role); err != nil {
		t.Fatalf("unmarshal control-plane-fault-role.yaml: %v", err)
	}

	var grantsPods, grantsEphemeralContainers, grantsExec bool
	for _, rule := range role.Rules {
		for _, res := range rule.Resources {
			switch res {
			case "pods":
				if containsAll(rule.Verbs, "get", "list") {
					grantsPods = true
				}
			case "pods/ephemeralcontainers":
				if containsAll(rule.Verbs, "get", "update") {
					grantsEphemeralContainers = true
				}
			case "pods/exec":
				if containsAll(rule.Verbs, "create") {
					grantsExec = true
				}
			}
		}
	}
	if !grantsPods {
		t.Errorf("role rules = %+v, want a rule granting get/list on pods", role.Rules)
	}
	if !grantsEphemeralContainers {
		t.Errorf("role rules = %+v, want a rule granting get/update on pods/ephemeralcontainers", role.Rules)
	}
	if !grantsExec {
		// Story 6.2's own addition: clear(target)'s cpu-stress reversal
		// execs into the ephemeral container to SIGKILL it (there's no way
		// to remove the container object itself).
		t.Errorf("role rules = %+v, want a rule granting create on pods/exec", role.Rules)
	}
}

// TestLoadEmbeddedChart_ControlPlaneServeRBACWiring guards the RBAC that
// control-plane's in-cluster `serve` process needs to start and answer
// requests. The first live-cluster deploy found `serve` crash-looping with
// `configmaps "cloudbench-metadata" is forbidden` because the chart granted
// its ServiceAccount only the Fault role -- nothing here caught it, since
// every other chart test asserts a template renders, not that the identity
// running the pod is allowed to make the calls the code makes.
func TestLoadEmbeddedChart_ControlPlaneServeRBACWiring(t *testing.T) {
	rendered := renderChart(t)

	var binding rbacSubjectShape
	bindingContent := findRenderedFile(t, rendered, "control-plane-serve-rolebinding.yaml")
	if err := yaml.Unmarshal([]byte(bindingContent), &binding); err != nil {
		t.Fatalf("unmarshal control-plane-serve-rolebinding.yaml: %v", err)
	}
	if binding.RoleRef.Kind != "Role" || binding.RoleRef.Name != "control-plane-serve" {
		t.Errorf("roleRef = %+v, want {Kind:Role Name:control-plane-serve}", binding.RoleRef)
	}
	if len(binding.Subjects) != 1 {
		t.Fatalf("subjects = %d, want exactly 1", len(binding.Subjects))
	}
	if binding.Subjects[0].Kind != "ServiceAccount" || binding.Subjects[0].Name != "control-plane" || binding.Subjects[0].Namespace != Namespace {
		t.Errorf("subjects[0] = %+v, want {Kind:ServiceAccount Name:control-plane Namespace:%s}", binding.Subjects[0], Namespace)
	}

	type roleRule struct {
		APIGroups     []string `json:"apiGroups"`
		Resources     []string `json:"resources"`
		ResourceNames []string `json:"resourceNames"`
		Verbs         []string `json:"verbs"`
	}
	var role struct {
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Rules []roleRule `json:"rules"`
	}
	roleContent := findRenderedFile(t, rendered, "control-plane-serve-role.yaml")
	if err := yaml.Unmarshal([]byte(roleContent), &role); err != nil {
		t.Fatalf("unmarshal control-plane-serve-role.yaml: %v", err)
	}

	// The binding must reference a Role that actually exists under that
	// name, in the namespace the ServiceAccount lives in -- otherwise the
	// binding dangles and serve fails exactly as it did before this fix.
	if role.Metadata.Name != binding.RoleRef.Name {
		t.Errorf("Role metadata.name = %q, want %q (the RoleBinding's roleRef.name)", role.Metadata.Name, binding.RoleRef.Name)
	}
	if role.Metadata.Namespace != Namespace {
		t.Errorf("Role metadata.namespace = %q, want %q", role.Metadata.Namespace, Namespace)
	}
	// No wildcard rules: the grants above are deliberately narrow.
	for _, rule := range role.Rules {
		if containsAny(rule.APIGroups, "*") || containsAny(rule.Resources, "*") || containsAny(rule.Verbs, "*") {
			t.Errorf("rule %+v uses a wildcard; the serve Role must list its grants explicitly", rule)
		}
	}

	// Each entry is one call `serve` makes; resourceName "" means the rule
	// need not be name-restricted.
	needs := []struct {
		group, resource, resourceName string
		verbs                         []string
	}{
		{"", "configmaps", metadataConfigMapName, []string{"get"}},
		{"", "configmaps", AutoscalerOwnedConfigMapName, []string{"get"}},
		{"", "configmaps", EpisodeConfigMapName, []string{"get"}},
		{"apps", "deployments", "", []string{"get"}},
		{"coordination.k8s.io", "leases", LockName, []string{"get"}},
		{"", "secrets", "", []string{"list"}},
	}
	for _, need := range needs {
		granted := false
		for _, rule := range role.Rules {
			if !containsAll(rule.APIGroups, need.group) || !containsAll(rule.Resources, need.resource) || !containsAll(rule.Verbs, need.verbs...) {
				continue
			}
			if len(rule.ResourceNames) > 0 && (need.resourceName == "" || !containsAll(rule.ResourceNames, need.resourceName)) {
				continue
			}
			granted = true
		}
		if !granted {
			t.Errorf("role rules = %+v, want a rule granting %v on %q/%s (name %q)", role.Rules, need.verbs, need.group, need.resource, need.resourceName)
		}
	}
}

// TestLoadEmbeddedChart_FaultDaemonTokenWiring guards the bearer-token
// authentication fix: both control-plane (the sender,
// internal/controlplane/faultinject.callFaultDaemon) and fault-daemon (the
// receiver, cmd/fault-daemon/handlers.go's authorized()) must source the
// identical FAULT_DAEMON_TOKEN env var from the same fault-daemon-token
// Secret's "token" key -- a mismatch here would silently leave every
// /apply and /revert call rejected with 401 against a live cluster, even
// though every other chart test would still pass (none of them decode env
// vars on these two manifests).
func TestLoadEmbeddedChart_FaultDaemonTokenWiring(t *testing.T) {
	rendered := renderChart(t)

	cases := []struct {
		fileSuffix string
	}{
		{"control-plane-deployment.yaml"},
		{"fault-daemon-daemonset.yaml"},
	}
	for _, tc := range cases {
		content := findRenderedFile(t, rendered, tc.fileSuffix)

		var shape secretEnvVarShape
		if err := yaml.Unmarshal([]byte(content), &shape); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.fileSuffix, err)
		}
		if len(shape.Spec.Template.Spec.Containers) != 1 {
			t.Fatalf("%s: containers = %d, want 1", tc.fileSuffix, len(shape.Spec.Template.Spec.Containers))
		}

		var found bool
		for _, env := range shape.Spec.Template.Spec.Containers[0].Env {
			if env.Name != "FAULT_DAEMON_TOKEN" {
				continue
			}
			found = true
			if env.Value != "" {
				t.Errorf("%s: FAULT_DAEMON_TOKEN has a literal value %q, want it sourced from a Secret", tc.fileSuffix, env.Value)
			}
			if env.ValueFrom == nil || env.ValueFrom.SecretKeyRef == nil {
				t.Fatalf("%s: FAULT_DAEMON_TOKEN has no valueFrom.secretKeyRef", tc.fileSuffix)
			}
			if env.ValueFrom.SecretKeyRef.Name != "fault-daemon-token" {
				t.Errorf("%s: FAULT_DAEMON_TOKEN secretKeyRef.name = %q, want %q", tc.fileSuffix, env.ValueFrom.SecretKeyRef.Name, "fault-daemon-token")
			}
			if env.ValueFrom.SecretKeyRef.Key != "token" {
				t.Errorf("%s: FAULT_DAEMON_TOKEN secretKeyRef.key = %q, want %q", tc.fileSuffix, env.ValueFrom.SecretKeyRef.Key, "token")
			}
		}
		if !found {
			t.Errorf("%s: no FAULT_DAEMON_TOKEN env var found", tc.fileSuffix)
		}
	}

	secretContent := findRenderedFile(t, rendered, "fault-daemon-token-secret.yaml")
	var secret struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Data map[string]string `json:"data"`
	}
	if err := yaml.Unmarshal([]byte(secretContent), &secret); err != nil {
		t.Fatalf("unmarshal fault-daemon-token-secret.yaml: %v", err)
	}
	if secret.Metadata.Name != "fault-daemon-token" {
		t.Errorf("Secret name = %q, want %q", secret.Metadata.Name, "fault-daemon-token")
	}
	if secret.Data["token"] == "" {
		t.Error("Secret data[token] is empty, want a generated value")
	}
}

func containsAny(haystack []string, wants ...string) bool {
	for _, h := range haystack {
		for _, w := range wants {
			if h == w {
				return true
			}
		}
	}
	return false
}

func containsAll(haystack []string, wants ...string) bool {
	set := map[string]bool{}
	for _, v := range haystack {
		set[v] = true
	}
	for _, w := range wants {
		if !set[w] {
			return false
		}
	}
	return true
}

func keysOf(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// --- warm-up dial (SPEC-autoscaler-readiness CAP-2) ----------------------

// warmupServiceValues returns one dialled service's own values block,
// after prometheusValues' shape.
func warmupServiceValues(t *testing.T, vals map[string]any, service string) map[string]any {
	t.Helper()
	svc, ok := vals[service].(map[string]any)
	if !ok {
		t.Fatalf("values[%q] is %T, want map", service, vals[service])
	}
	return svc
}

// cpuRampValues is the minimal valid dial: the mandatory primary knob
// with a point below 1 and a last point of exactly 1.
func cpuRampValues() map[string]any {
	return map[string]any{
		"enabled": true,
		"cpu": map[string]any{
			"rampByTime": []any{
				map[string]any{"at": "0s", "capacity": 0.25},
				map[string]any{"at": "45s", "capacity": 1.0},
			},
		},
	}
}

// warmupDeploymentShape is the pod-template surface the dial touches:
// the checksum annotation, the container's args and volumeMounts, and the
// pod's volumes.
type warmupDeploymentShape struct {
	Spec struct {
		Template struct {
			Metadata struct {
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
			Spec struct {
				Containers []struct {
					Args         []string `json:"args"`
					VolumeMounts []struct {
						Name      string `json:"name"`
						MountPath string `json:"mountPath"`
						ReadOnly  bool   `json:"readOnly"`
					} `json:"volumeMounts"`
				} `json:"containers"`
				Volumes []struct {
					Name      string `json:"name"`
					ConfigMap struct {
						Name  string `json:"name"`
						Items []struct {
							Key  string `json:"key"`
							Path string `json:"path"`
						} `json:"items"`
					} `json:"configMap"`
				} `json:"volumes"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

func warmupDeployment(t *testing.T, rendered map[string]string, service string) warmupDeploymentShape {
	t.Helper()
	var dep warmupDeploymentShape
	file := "/" + service + "-deployment.yaml"
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, file)), &dep); err != nil {
		t.Fatalf("unmarshal %s: %v", file, err)
	}
	if len(dep.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("%s: containers = %d, want 1", file, len(dep.Spec.Template.Spec.Containers))
	}
	return dep
}

// warmupConfigMapData parses the rendered warm-up ConfigMap and returns
// its data map, keyed "<service>.yaml".
func warmupConfigMapData(t *testing.T, rendered map[string]string) map[string]string {
	t.Helper()
	var cm struct {
		Data map[string]string `json:"data"`
	}
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, "warmup-configmap.yaml")), &cm); err != nil {
		t.Fatalf("unmarshal warmup-configmap.yaml: %v", err)
	}
	return cm.Data
}

// TestLoadEmbeddedChart_WarmupOffByDefault is the matrix's default-render
// row, and the half of the dial's contract that is easiest to break
// without noticing: with no overrides the three Deployments must carry no
// warm-up argument, no volume, no volumeMount and no checksum
// annotation, and no warmup-config ConfigMap may exist at all -- not an
// empty one. TestLoadEmbeddedChart_DeploymentArgs already pins the exact
// arg slices on pure defaults; this adds the surfaces that test does not
// look at.
func TestLoadEmbeddedChart_WarmupOffByDefault(t *testing.T) {
	rendered := renderChart(t)

	if content := findRenderedFile(t, rendered, "warmup-configmap.yaml"); strings.TrimSpace(content) != "" {
		t.Errorf("warmup-configmap.yaml renders %q on defaults, want nothing at all", content)
	}

	for _, service := range []string{"frontend", "catalog", "checkout"} {
		dep := warmupDeployment(t, rendered, service)
		container := dep.Spec.Template.Spec.Containers[0]
		if slices.Contains(container.Args, "--warmup-config") {
			t.Errorf("%s: args = %v, want no --warmup-config with the dial off", service, container.Args)
		}
		if len(container.VolumeMounts) != 0 {
			t.Errorf("%s: volumeMounts = %v, want none with the dial off", service, container.VolumeMounts)
		}
		if len(dep.Spec.Template.Spec.Volumes) != 0 {
			t.Errorf("%s: volumes = %v, want none with the dial off", service, dep.Spec.Template.Spec.Volumes)
		}
		if _, ok := dep.Spec.Template.Metadata.Annotations["checksum/warmup-config"]; ok {
			t.Errorf("%s: pod template carries checksum/warmup-config with the dial off", service)
		}
	}

	// orders is deliberately excluded (SPEC.md CAP-2): it exposes no
	// inbound HTTP domain route, so a request-driven dial would never run
	// on it. Enabling it is not a thing an operator can do by accident --
	// there is no value to set -- but a later story adding one by
	// copy-paste would be caught here.
	orders := warmupDeployment(t, rendered, "orders")
	if slices.Contains(orders.Spec.Template.Spec.Containers[0].Args, "--warmup-config") {
		t.Errorf("orders carries --warmup-config; it has no inbound HTTP domain route, so a dial on it would never run")
	}
}

// TestLoadEmbeddedChart_WarmupEnabledOnOneService is the matrix's
// dial-enabled row. Enabling one service's dial must add the ConfigMap
// key, the volume, the mount, the argument and the checksum annotation to
// that service alone, and leave the other two byte-for-byte what they
// render by default -- a template reading the wrong values path is
// exactly the mistake three near-identical blocks invite.
//
// Run over all three services, not just catalog, because their templates
// are not actually near-identical: frontend's args are a single inline
// flow sequence with the dial's two arguments appended inside it (kept
// that way so the dial-off render stays byte-for-byte today's), which is
// a branch nothing else in the chart has. A missing comma or quote there
// renders args that are invalid or wrong, and a catalog-only test parses
// none of it.
func TestLoadEmbeddedChart_WarmupEnabledOnOneService(t *testing.T) {
	base := renderChart(t)
	all := []string{"frontend", "catalog", "checkout"}

	for _, service := range all {
		t.Run(service, func(t *testing.T) {
			rendered := renderChartWithValues(t, func(vals map[string]any) {
				warmupServiceValues(t, vals, service)["warmup"] = cpuRampValues()
			})

			cm := findRenderedFile(t, rendered, "warmup-configmap.yaml")
			if !strings.Contains(cm, service+".yaml: |") {
				t.Errorf("warmup-configmap.yaml has no %s.yaml key:\n%s", service, cm)
			}
			for _, other := range all {
				if other == service {
					continue
				}
				if strings.Contains(cm, other+".yaml:") {
					t.Errorf("warmup-configmap.yaml carries a %s.yaml key for a service whose dial is off:\n%s", other, cm)
				}
			}

			dep := warmupDeployment(t, rendered, service)
			container := dep.Spec.Template.Spec.Containers[0]
			if !slices.Contains(container.Args, "--warmup-config") {
				t.Errorf("%s args = %v, want --warmup-config", service, container.Args)
			}
			// The path is the same literal in all three Deployments,
			// because each pod projects only its own key under the fixed
			// name warmup.yaml.
			if !slices.Contains(container.Args, "/etc/cloudbench/warmup/warmup.yaml") {
				t.Errorf("%s args = %v, want the mounted config path", service, container.Args)
			}
			// The dial's two arguments are appended, never substituted:
			// the service's own existing arguments must all survive.
			for _, want := range warmupDeployment(t, base, service).Spec.Template.Spec.Containers[0].Args {
				if !slices.Contains(container.Args, want) {
					t.Errorf("%s args = %v, want it to still carry %q from the dial-off render", service, container.Args, want)
				}
			}
			if len(container.VolumeMounts) != 1 || container.VolumeMounts[0].MountPath != "/etc/cloudbench/warmup" || !container.VolumeMounts[0].ReadOnly {
				t.Errorf("%s volumeMounts = %+v, want one read-only mount at /etc/cloudbench/warmup", service, container.VolumeMounts)
			}
			vols := dep.Spec.Template.Spec.Volumes
			if len(vols) != 1 || vols[0].ConfigMap.Name != "cloudbench-warmup" {
				t.Fatalf("%s volumes = %+v, want one cloudbench-warmup ConfigMap volume", service, vols)
			}
			if len(vols[0].ConfigMap.Items) != 1 || vols[0].ConfigMap.Items[0].Key != service+".yaml" || vols[0].ConfigMap.Items[0].Path != "warmup.yaml" {
				t.Errorf("%s volume items = %+v, want only %s.yaml projected as warmup.yaml -- no pod may read another service's curve", service, vols[0].ConfigMap.Items, service)
			}
			if vols[0].Name != container.VolumeMounts[0].Name {
				t.Errorf("%s volume %q and volumeMount %q do not match, so the mount would not resolve", service, vols[0].Name, container.VolumeMounts[0].Name)
			}
			if dep.Spec.Template.Metadata.Annotations["checksum/warmup-config"] == "" {
				t.Errorf("%s pod template has no checksum/warmup-config annotation; without it a config-only helm upgrade is a silent no-op", service)
			}

			// The other two dialled services are untouched, byte for byte.
			for _, other := range all {
				if other == service {
					continue
				}
				file := "/" + other + "-deployment.yaml"
				if got, want := findRenderedFile(t, rendered, file), findRenderedFile(t, base, file); got != want {
					t.Errorf("%s changed when only %s's dial was enabled:\ngot:\n%s\nwant:\n%s", file, service, got, want)
				}
			}
		})
	}
}

// TestLoadEmbeddedChart_WarmupChecksumAnnotation guards the same silent
// no-op the Prometheus config annotation guards (deferred-work.md, Story
// 4.1): internal/warmup reads its file once at startup and nothing
// reloads it, so a `helm upgrade` that edits only the ramp would leave
// the pod template byte-identical, nothing would roll, and the new curve
// would never take effect.
//
// It must hash THAT SERVICE'S OWN KEY, not the whole multi-key ConfigMap.
// The all-three-on case below is what distinguishes the two: hashing the
// ConfigMap gives every dialled Deployment the same value, so retuning
// one service's ramp rolls all of them and discards warm state the
// operator never touched -- on a benchmark, the baseline the run was
// being compared against.
func TestLoadEmbeddedChart_WarmupChecksumAnnotation(t *testing.T) {
	all := []string{"frontend", "catalog", "checkout"}
	// Each service gets a distinguishable ramp. Identical ramps would
	// hash identically whether the annotation covers one key or the whole
	// ConfigMap, so the three would be indistinguishable and this test
	// could not tell the two implementations apart.
	ramp := func(first float64) map[string]any {
		w := cpuRampValues()
		w["cpu"] = map[string]any{
			"rampByTime": []any{
				map[string]any{"at": "0s", "capacity": first},
				map[string]any{"at": "45s", "capacity": 1.0},
			},
		}
		return w
	}
	firsts := map[string]float64{"frontend": 0.1, "catalog": 0.2, "checkout": 0.3}
	enableAll := func(vals map[string]any) {
		for _, service := range all {
			warmupServiceValues(t, vals, service)["warmup"] = ramp(firsts[service])
		}
	}

	rendered := renderChartWithValues(t, enableAll)
	data := warmupConfigMapData(t, rendered)

	got := map[string]string{}
	for _, service := range all {
		got[service] = warmupDeployment(t, rendered, service).Spec.Template.Metadata.Annotations["checksum/warmup-config"]
		// The annotation is the sha256 of the content handed to that pod.
		// The ConfigMap's block scalar adds the trailing newline the
		// template's own toYaml does not, so it is trimmed before
		// hashing -- the bytes compared are the key's content, not its
		// YAML presentation.
		want := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSuffix(data[service+".yaml"], "\n"))))
		if got[service] != want {
			t.Errorf("%s checksum/warmup-config = %q, want %q (sha256 of its own ConfigMap key)", service, got[service], want)
		}
	}

	// Hashing the whole ConfigMap would make all three equal, since every
	// dialled Deployment would be hashing the same document.
	if got["frontend"] == got["catalog"] || got["catalog"] == got["checkout"] {
		t.Errorf("checksum/warmup-config is shared between services with different ramps (%v); it must cover only each service's own key, or retuning one ramp rolls every dialled pod", got)
	}

	// Retuning one service's ramp must move that service's annotation and
	// leave the other two exactly where they were.
	changed := renderChartWithValues(t, func(vals map[string]any) {
		enableAll(vals)
		warmupServiceValues(t, vals, "catalog")["warmup"] = ramp(0.5)
	})
	for _, service := range all {
		after := warmupDeployment(t, changed, service).Spec.Template.Metadata.Annotations["checksum/warmup-config"]
		if service == "catalog" {
			if after == got[service] {
				t.Errorf("catalog checksum/warmup-config = %q both before and after its own ramp changed, so a config-only upgrade would not roll the pod", after)
			}
			continue
		}
		if after != got[service] {
			t.Errorf("%s checksum/warmup-config moved from %q to %q when only catalog's ramp changed, so retuning one service rolls the others and throws away their warm state", service, got[service], after)
		}
	}
}

// TestLoadEmbeddedChart_WarmupConfigMapParsesAsWarmupConfig is the one
// assertion that stops the chart and the Go reader drifting apart: the
// rendered ConfigMap content is unmarshalled strictly into warmup.Config
// -- the same UnmarshalStrict the service's own loader uses, so a key the
// chart renders but the struct does not know fails here -- and then run
// through the same Validate the service runs at startup.
func TestLoadEmbeddedChart_WarmupConfigMapParsesAsWarmupConfig(t *testing.T) {
	full := map[string]any{
		"enabled":      true,
		"startupDelay": "5s",
		// 2 CPU-seconds / 0.25 cores = 8s of wall clock, inside every
		// dialled service's 12s readiness budget (AD-26).
		"startupBurn": "2s",
		"cpu": map[string]any{
			"rampByTime": []any{
				map[string]any{"at": "0s", "capacity": 0.25},
				map[string]any{"at": "45s", "capacity": 1.0},
			},
			"rampByRequests": []any{
				map[string]any{"at": 0, "capacity": 0.25},
				map[string]any{"at": 500, "capacity": 1.0},
			},
		},
		"requestTime": map[string]any{
			"rampByTime": []any{
				map[string]any{"at": "0s", "capacity": 0.5},
				map[string]any{"at": "20s", "capacity": 1.0},
			},
		},
	}
	rendered := renderChartWithValues(t, func(vals map[string]any) {
		for _, service := range []string{"frontend", "catalog", "checkout"} {
			warmupServiceValues(t, vals, service)["warmup"] = full
		}
	})

	data := warmupConfigMapData(t, rendered)
	if len(data) != 3 {
		t.Fatalf("ConfigMap data has %d keys (%v), want one per dialled service", len(data), data)
	}

	for _, service := range []string{"frontend", "catalog", "checkout"} {
		body, ok := data[service+".yaml"]
		if !ok {
			t.Fatalf("ConfigMap has no %s.yaml key", service)
		}
		var cfg warmup.Config
		if err := yaml.UnmarshalStrict([]byte(body), &cfg); err != nil {
			t.Fatalf("%s.yaml does not parse strictly into warmup.Config: %v\n%s", service, err, body)
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("%s.yaml fails warmup.Validate(), which the service runs at startup: %v\n%s", service, err, body)
		}
		if !cfg.Enabled || cfg.StartupDelay != "5s" || cfg.StartupBurn != "2s" {
			t.Errorf("%s.yaml = %+v, want the rendered values preserved", service, cfg)
		}
		if len(cfg.CPU.RampByTime) != 2 || len(cfg.CPU.RampByRequests) != 2 || len(cfg.RequestTime.RampByTime) != 2 {
			t.Errorf("%s.yaml ramps = %+v, want both axes and both knobs preserved", service, cfg)
		}
	}
}

// TestLoadEmbeddedChart_WarmupGuards covers the matrix's six
// render-failure rows. Every one of these values renders cleanly without
// a guard and then defeats the dial silently: a capacity out of range, a
// table that cannot be interpolated, a ramp that never converges, a CPU
// table that imposes no cost, a request-time knob standing alone, or a
// request axis with no time axis to guarantee convergence. The message
// must name templates/_warmup.tpl, because Helm attributes a `fail` to
// whichever template was rendering -- which for these is usually a
// Deployment's checksum include, a file with no guard in it.
func TestLoadEmbeddedChart_WarmupGuards(t *testing.T) {
	withCPU := func(points []any) map[string]any {
		return map[string]any{"enabled": true, "cpu": map[string]any{"rampByTime": points}}
	}
	point := func(at any, capacity float64) map[string]any {
		return map[string]any{"at": at, "capacity": capacity}
	}

	cases := []struct {
		name     string
		warmup   map[string]any
		wantText string
	}{
		{
			name:     "capacity of zero",
			warmup:   withCPU([]any{point("0s", 0), point("45s", 1.0)}),
			wantText: "must be in (0, 1]",
		},
		{
			name:     "capacity above one",
			warmup:   withCPU([]any{point("0s", 1.5), point("45s", 1.0)}),
			wantText: "must be in (0, 1]",
		},
		{
			name:     "points out of order",
			warmup:   withCPU([]any{point("45s", 0.25), point("10s", 1.0)}),
			wantText: "strictly increasing",
		},
		{
			name:     "fewer than two points",
			warmup:   withCPU([]any{point("0s", 1.0)}),
			wantText: "at least 2",
		},
		{
			name:     "ramp never reaches warm",
			warmup:   withCPU([]any{point("0s", 0.25), point("45s", 0.8)}),
			wantText: "converge to warm",
		},
		{
			name: "cpu table is a legal no-op",
			warmup: map[string]any{
				"enabled":     true,
				"cpu":         map[string]any{"rampByTime": []any{point("0s", 1.0), point("45s", 1.0)}},
				"requestTime": map[string]any{"rampByTime": []any{point("0s", 0.5), point("20s", 1.0)}},
			},
			wantText: "no cost at all",
		},
		{
			name: "request-time knob alone",
			warmup: map[string]any{
				"enabled":     true,
				"requestTime": map[string]any{"rampByTime": []any{point("0s", 0.5), point("20s", 1.0)}},
			},
			wantText: "mandatory primary knob",
		},
		{
			name: "request axis without a time axis",
			warmup: map[string]any{
				"enabled": true,
				"cpu":     map[string]any{"rampByRequests": []any{point(0, 0.25), point(500, 1.0)}},
			},
			wantText: "mandatory whenever the request axis is used",
		},
		{
			name:     "unparseable startup delay",
			warmup:   map[string]any{"enabled": true, "startupDelay": "soon", "cpu": map[string]any{"rampByTime": []any{point("0s", 0.25), point("45s", 1.0)}}},
			wantText: "startupDelay",
		},
		{
			name:     "unparseable point",
			warmup:   withCPU([]any{point("soon", 0.25), point("45s", 1.0)}),
			wantText: "not a duration this chart can order",
		},
		{
			name: "request-time ramp is a cost-free no-op",
			warmup: map[string]any{
				"enabled":     true,
				"cpu":         map[string]any{"rampByTime": []any{point("0s", 0.25), point("45s", 1.0)}},
				"requestTime": map[string]any{"rampByTime": []any{point("0s", 1.0), point("20s", 1.0)}},
			},
			wantText: "no cost at all",
		},
		{
			name:     "negative point",
			warmup:   withCPU([]any{point("-5s", 0.25), point("45s", 1.0)}),
			wantText: "is negative",
		},
		{
			name:     "negative startup delay",
			warmup:   map[string]any{"enabled": true, "startupDelay": "-5s", "cpu": map[string]any{"rampByTime": []any{point("0s", 0.25), point("45s", 1.0)}}},
			wantText: "is negative",
		},
		{
			name:     "enabled set as a string",
			warmup:   map[string]any{"enabled": "false", "cpu": map[string]any{"rampByTime": []any{point("0s", 0.25), point("45s", 1.0)}}},
			wantText: "not a boolean",
		},
		{
			name:     "dial is a scalar",
			warmup:   nil, // replaced below
			wantText: "not a dial",
		},
		{
			name:     "knob is a scalar",
			warmup:   map[string]any{"enabled": true, "cpu": 0.25},
			wantText: "not a ramp",
		},
		{
			name:     "axis is a scalar",
			warmup:   map[string]any{"enabled": true, "cpu": map[string]any{"rampByTime": "0s"}},
			wantText: "not a list of points",
		},
		{
			name:     "quoted capacity",
			warmup:   withCPU([]any{map[string]any{"at": "0s", "capacity": "0.25"}, point("45s", 1.0)}),
			wantText: "not a number",
		},
		{
			name:     "bare number on the time axis",
			warmup:   withCPU([]any{map[string]any{"at": 0, "capacity": 0.25}, point("45s", 1.0)}),
			wantText: "not a duration string",
		},
		{
			name:     "unknown key",
			warmup:   map[string]any{"enabled": true, "rampByTime": []any{}, "cpu": map[string]any{"rampByTime": []any{point("0s", 0.25), point("45s", 1.0)}}},
			wantText: "unknown key",
		},
		{
			name: "request axis given a duration",
			warmup: map[string]any{
				"enabled": true,
				"cpu": map[string]any{
					"rampByTime":     []any{point("0s", 0.25), point("45s", 1.0)},
					"rampByRequests": []any{point("0s", 0.25), point("500", 1.0)},
				},
			},
			wantText: "is quoted",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				if tc.warmup == nil {
					// A scalar where the whole dial should be -- a shape
					// the table's own field type cannot express.
					warmupServiceValues(t, vals, "catalog")["warmup"] = true
					return
				}
				warmupServiceValues(t, vals, "catalog")["warmup"] = tc.warmup
			})
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("render error = %v, want it to explain %q", err, tc.wantText)
			}
			if !strings.Contains(err.Error(), "catalog.warmup") {
				t.Errorf("render error = %v, want it to name the offending value's own path", err)
			}
			if !strings.Contains(err.Error(), "templates/_warmup.tpl") {
				t.Errorf("render error = %v, want it to name templates/_warmup.tpl, the file holding the guard", err)
			}
		})
	}

	// And the same violations must be refused by the service's own
	// loader, which is the point of enforcing them twice (AD-25): a
	// hand-written ConfigMap never passes through the chart at all. The
	// Go-side coverage lives in internal/warmup's TestValidate_Rejections.
}

// TestLoadEmbeddedChart_WarmupRejectedOnUndialledServices closes the
// quietest hole the dial had: a `warmup` block on a service that cannot
// carry one rendered, validated and wired absolutely nothing, with no
// `fail` and no warning. `--set orders.warmup.enabled=true` looked
// accepted, and an operator had every reason to believe a dial was
// running -- the kind of thing a measurement run is spent discovering.
//
// orders is the live case (SPEC.md CAP-2 excludes it: no inbound HTTP
// domain route, so a request-driven dial would never run and a
// time-driven one would have no served traffic to slow), but a misspelled
// or simply wrong key has to fail for the same reason.
func TestLoadEmbeddedChart_WarmupRejectedOnUndialledServices(t *testing.T) {
	for _, service := range []string{"orders", "controlPlane", "prometheus", "redis"} {
		t.Run(service, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				warmupServiceValues(t, vals, service)["warmup"] = cpuRampValues()
			})
			if !strings.Contains(err.Error(), service) {
				t.Errorf("render error = %v, want it to name %q", err, service)
			}
			if !strings.Contains(err.Error(), "cannot carry a warm-up dial") {
				t.Errorf("render error = %v, want it to say the service cannot carry a dial", err)
			}
			if !strings.Contains(err.Error(), "templates/_warmup.tpl") {
				t.Errorf("render error = %v, want it to name templates/_warmup.tpl, the file holding the guard", err)
			}
		})
	}

	// And an undialled service with the block set to `enabled: false` is
	// refused too: the complaint is that the block is there at all, since
	// nothing will ever read it.
	err := renderChartExpectingError(t, func(vals map[string]any) {
		warmupServiceValues(t, vals, "orders")["warmup"] = map[string]any{"enabled": false}
	})
	if !strings.Contains(err.Error(), "cannot carry a warm-up dial") {
		t.Errorf("render error = %v, want a disabled block on orders refused as well -- nothing would ever read it", err)
	}
}

// TestLoadEmbeddedChart_WarmupDefaultBlockValidates is the only test that
// exercises the `warmup:` block values.yaml actually ships. Every other
// warm-up test replaces `["warmup"]` wholesale with a literal built here,
// so the shipped block -- its key names, its `cpu: {}` and
// `requestTime: {}` placeholders, its `startupDelay: 0s` -- reaches
// neither the guard template nor warmup.Config, and a key added to one of
// the three definitions without the other two would pass the whole suite.
//
// This mutates only what an operator turning the dial on would mutate,
// leaving the rest of the shipped block in place, and then puts the result
// through both validators. The startup-burn story added `startupBurn: 0s`
// to that block, which is exactly the case this exists for: the key has to
// parse into warmup.Config, pass its Validate, and mean "no burn".
func TestLoadEmbeddedChart_WarmupDefaultBlockValidates(t *testing.T) {
	for _, service := range []string{"frontend", "catalog", "checkout"} {
		t.Run(service, func(t *testing.T) {
			rendered := renderChartWithValues(t, func(vals map[string]any) {
				w, ok := warmupServiceValues(t, vals, service)["warmup"].(map[string]any)
				if !ok {
					t.Fatalf("values[%q].warmup is %T, want the map values.yaml ships", service, warmupServiceValues(t, vals, service)["warmup"])
				}
				// Exactly the two edits turning the shipped block on.
				w["enabled"] = true
				w["cpu"] = map[string]any{
					"rampByTime": []any{
						map[string]any{"at": "0s", "capacity": 0.25},
						map[string]any{"at": "45s", "capacity": 1.0},
					},
				}
			})

			body, ok := warmupConfigMapData(t, rendered)[service+".yaml"]
			if !ok {
				t.Fatalf("ConfigMap has no %s.yaml key", service)
			}
			var cfg warmup.Config
			if err := yaml.UnmarshalStrict([]byte(body), &cfg); err != nil {
				t.Fatalf("the warmup block values.yaml ships does not parse strictly into warmup.Config: %v\n%s", err, body)
			}
			if err := cfg.Validate(); err != nil {
				t.Fatalf("the warmup block values.yaml ships fails warmup.Validate(), which the service runs at startup: %v\n%s", err, body)
			}
			// The shipped placeholders must survive as the absent ramps
			// they are meant to be, not as empty ones the loader has to
			// special-case.
			if cfg.RequestTime != nil && (len(cfg.RequestTime.RampByTime) != 0 || len(cfg.RequestTime.RampByRequests) != 0) {
				t.Errorf("%s.yaml carries requestTime points the default block does not configure: %+v", service, cfg.RequestTime)
			}
			// The shipped burn is the off position, and it has to survive
			// as that rather than as something the loader special-cases.
			if cfg.StartupBurn != "0s" {
				t.Errorf("%s.yaml startupBurn = %q, want the shipped %q (the off position)", service, cfg.StartupBurn, "0s")
			}
		})
	}
}

// --- probe timings and the startup CPU burn's bound (AD-26) ---------------

// probeTimingsShape is the numeric probe surface the warm-up dial's
// startup-burn guard reads. probesShape above decodes only httpGet.path.
type probeTimingsShape struct {
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					ReadinessProbe probeTiming `json:"readinessProbe"`
					LivenessProbe  probeTiming `json:"livenessProbe"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

type probeTiming struct {
	InitialDelaySeconds int `json:"initialDelaySeconds"`
	PeriodSeconds       int `json:"periodSeconds"`
	FailureThreshold    int `json:"failureThreshold"`
}

func probeTimings(t *testing.T, rendered map[string]string, service string) (readiness, liveness probeTiming) {
	t.Helper()
	file := "/" + service + "-deployment.yaml"
	var dep probeTimingsShape
	if err := yaml.Unmarshal([]byte(findRenderedFile(t, rendered, file)), &dep); err != nil {
		t.Fatalf("unmarshal %s: %v", file, err)
	}
	if len(dep.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("%s: containers = %d, want 1", file, len(dep.Spec.Template.Spec.Containers))
	}
	c := dep.Spec.Template.Spec.Containers[0]
	return c.ReadinessProbe, c.LivenessProbe
}

// probeValues returns one dialled service's `probes` block out of the
// chart's values, after warmupServiceValues' shape.
func probeValues(t *testing.T, vals map[string]any, service string) map[string]any {
	t.Helper()
	p, ok := warmupServiceValues(t, vals, service)["probes"].(map[string]any)
	if !ok {
		t.Fatalf("values[%q].probes is %T, want map", service, warmupServiceValues(t, vals, service)["probes"])
	}
	return p
}

func probeBlockValues(t *testing.T, vals map[string]any, service, probe string) map[string]any {
	t.Helper()
	b, ok := probeValues(t, vals, service)[probe].(map[string]any)
	if !ok {
		t.Fatalf("values[%q].probes.%s is %T, want map", service, probe, probeValues(t, vals, service)[probe])
	}
	return b
}

// cpuLimit overrides one service's rendered CPU limit, which is the
// divisor the startup burn's bound is computed with.
func cpuLimit(t *testing.T, vals map[string]any, service string, cpu any) {
	t.Helper()
	res, ok := warmupServiceValues(t, vals, service)["resources"].(map[string]any)
	if !ok {
		t.Fatalf("values[%q].resources is %T, want map", service, warmupServiceValues(t, vals, service)["resources"])
	}
	limits, ok := res["limits"].(map[string]any)
	if !ok {
		t.Fatalf("values[%q].resources.limits is %T, want map", service, res["limits"])
	}
	limits["cpu"] = cpu
}

// burnValues is a minimal valid dial carrying a startup burn.
func burnValues(burn any) map[string]any {
	w := cpuRampValues()
	w["startupBurn"] = burn
	return w
}

// TestLoadEmbeddedChart_ProbeTimingsRenderFromValues is the default-render
// row for the six probe fields that moved into values.yaml, and the only
// test that pins them at all: before this story every one of them was a
// literal in a Deployment template and a repo-wide grep for
// initialDelaySeconds/periodSeconds/failureThreshold over every *_test.go
// returned nothing, so the 65s budgets catalog-deployment.yaml's own
// comment reasons about were pinned by nothing.
//
// The figures are today's exactly. The one visible change is
// failureThreshold, which AD-26 requires the chart to render explicitly on
// every probe a guard reads so that "computed from the chart" stays
// literally true -- it newly appears on all three readiness probes and on
// frontend's liveness probe.
func TestLoadEmbeddedChart_ProbeTimingsRenderFromValues(t *testing.T) {
	rendered := renderChart(t)

	cases := []struct {
		service             string
		readiness, liveness probeTiming
	}{
		// frontend: readiness 2 + 2x5 = 12s, liveness 5 + 2x10 = 25s.
		{"frontend", probeTiming{2, 5, 3}, probeTiming{5, 10, 3}},
		// catalog/checkout: the same readiness probe as frontend (12s),
		// with a 65s liveness initialDelaySeconds sized past their own
		// startup retry chains (65 + 2x10 = 85s, as each template's own
		// comment states). Readiness is the tighter of the two, which is
		// what the burn's bound selects.
		{"catalog", probeTiming{2, 5, 3}, probeTiming{65, 10, 3}},
		{"checkout", probeTiming{2, 5, 3}, probeTiming{65, 10, 3}},
	}
	for _, tc := range cases {
		t.Run(tc.service, func(t *testing.T) {
			readiness, liveness := probeTimings(t, rendered, tc.service)
			if readiness != tc.readiness {
				t.Errorf("readinessProbe = %+v, want %+v", readiness, tc.readiness)
			}
			if liveness != tc.liveness {
				t.Errorf("livenessProbe = %+v, want %+v", liveness, tc.liveness)
			}
		})
	}

	// And the fields really come from values rather than having been left
	// as literals: an override has to reach the manifest.
	overridden := renderChartWithValues(t, func(vals map[string]any) {
		b := probeBlockValues(t, vals, "catalog", "readiness")
		b["initialDelaySeconds"] = 7
		b["periodSeconds"] = 11
		b["failureThreshold"] = 4
	})
	readiness, _ := probeTimings(t, overridden, "catalog")
	if want := (probeTiming{7, 11, 4}); readiness != want {
		t.Errorf("catalog readinessProbe = %+v after overriding its values, want %+v -- the fields are still literals in the template", readiness, want)
	}
}

// TestLoadEmbeddedChart_WarmupStartupBurnWithinBudget is the matrix's
// accepted rows: a burn whose wall-clock cost fits inside the service's
// own tighter probe budget renders, and the ConfigMap carries it.
func TestLoadEmbeddedChart_WarmupStartupBurnWithinBudget(t *testing.T) {
	cases := []struct {
		name   string
		burn   string
		mutate func(t *testing.T, vals map[string]any)
	}{
		// 2 CPU-seconds / 0.25 cores = 8s of wall clock, inside the 12s
		// readiness budget.
		{name: "well inside the budget at the default limit", burn: "2s"},
		// 3 / 0.25 = 12s exactly. The documented ~3 CPU-second ceiling,
		// pinned AT its boundary rather than only well either side of it:
		// the comparison is `wall > budget` on floats, so exactly-equal
		// must pass or the ceiling quoted in values.yaml and
		// _warmup.tpl is off by one period.
		{name: "exactly at the documented ceiling", burn: "3s"},
		// A whole core makes the same figure cost a quarter as much wall
		// clock, so the divisor is demonstrably the rendered limit.
		{name: "a bigger burn bought with a bigger CPU limit", burn: "10s", mutate: func(t *testing.T, vals map[string]any) {
			cpuLimit(t, vals, "catalog", "1")
		}},
		{name: "zero is the off position", burn: "0s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rendered := renderChartWithValues(t, func(vals map[string]any) {
				warmupServiceValues(t, vals, "catalog")["warmup"] = burnValues(tc.burn)
				if tc.mutate != nil {
					tc.mutate(t, vals)
				}
			})
			body, ok := warmupConfigMapData(t, rendered)["catalog.yaml"]
			if !ok {
				t.Fatalf("ConfigMap has no catalog.yaml key")
			}
			if !strings.Contains(body, "startupBurn: "+tc.burn) {
				t.Errorf("catalog.yaml = %q, want it to carry startupBurn %q", body, tc.burn)
			}
			var cfg warmup.Config
			if err := yaml.UnmarshalStrict([]byte(body), &cfg); err != nil {
				t.Fatalf("catalog.yaml does not parse strictly into warmup.Config: %v\n%s", err, body)
			}
			if err := cfg.Validate(); err != nil {
				t.Fatalf("catalog.yaml fails the Validate the service runs at startup: %v\n%s", err, body)
			}
			if cfg.StartupBurn != tc.burn {
				t.Errorf("StartupBurn = %q, want %q", cfg.StartupBurn, tc.burn)
			}
		})
	}
}

// TestLoadEmbeddedChart_WarmupStartupBurnOverBudget is AD-26's render-time
// MUST, and the two rows that prove the bound is COMPUTED rather than
// typed into the guard: tightening one probe's periodSeconds alone, and
// lowering the CPU limit alone, each turn a passing burn into a failing
// one. A constant in templates/_warmup.tpl would pass both.
func TestLoadEmbeddedChart_WarmupStartupBurnOverBudget(t *testing.T) {
	cases := []struct {
		name       string
		burn       string
		mutate     func(t *testing.T, vals map[string]any)
		wantTexts  []string
		wantAbsent []string
	}{
		{
			// 4 / 0.25 = 16s against a 12s readiness budget.
			name:      "burn over the budget at the default limit",
			burn:      "4s",
			wantTexts: []string{"16s of wall clock", "readiness probe budget of 12s"},
		},
		{
			// 3.001 / 0.25 = 12.004s: one millisecond of CPU past the
			// documented ceiling has to be refused, or the ceiling is
			// decorative.
			name:      "one millisecond past the documented ceiling",
			burn:      "3001ms",
			wantTexts: []string{"readiness probe budget of 12s"},
		},
		{
			// The bound followed the value: readiness becomes
			// 2 + 2x1 = 4s, so a burn that rendered a moment ago does not.
			name: "a tightened probe period tightens the ceiling",
			burn: "2s",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "catalog", "readiness")["periodSeconds"] = 1
			},
			wantTexts: []string{"8s of wall clock", "readiness probe budget of 4s", "periodSeconds 1"},
		},
		{
			// The divisor is the rendered limit, not a constant: the same
			// 2s burn that fits at 250m costs 20s at 100m.
			name: "a smaller CPU limit tightens the ceiling",
			burn: "2s",
			mutate: func(t *testing.T, vals map[string]any) {
				cpuLimit(t, vals, "catalog", "100m")
			},
			wantTexts: []string{"20s of wall clock", "catalog.resources.limits.cpu = 0.1 core(s)"},
		},
		{
			// Liveness can be the tighter of the two, and then it has to
			// be the one selected -- the guard must not be hard-wired to
			// readiness just because readiness governs by default.
			name: "liveness is selected when it is the tighter one",
			burn: "2s",
			mutate: func(t *testing.T, vals map[string]any) {
				l := probeBlockValues(t, vals, "catalog", "liveness")
				l["initialDelaySeconds"] = 1
				l["periodSeconds"] = 1
				l["failureThreshold"] = 2
			},
			wantTexts: []string{"liveness probe budget of 2s", "which here is liveness"},
		},
		{
			// Above one core the divisor is capped at 1: the burn is a
			// single goroutine, so it cannot accrue more than one
			// CPU-second per wall-clock second however large the limit
			// is. Dividing by the raw 2 would model 10s, pass the 12s
			// budget and leave the pod deaf ~20s -- an inverted-safety
			// hole, and the one direction that renders and then breaks.
			name: "a CPU limit above one core does not buy the burn room",
			burn: "20s",
			mutate: func(t *testing.T, vals map[string]any) {
				cpuLimit(t, vals, "catalog", "2")
			},
			wantTexts: []string{
				"20s of wall clock",
				"20 CPU-second(s) / 1 core(s)",
				"CAPPED at 1 core even though catalog.resources.limits.cpu = 2 core(s)",
			},
			// And the remedy must not send the operator to raise a limit
			// that cannot help.
			wantAbsent: []string{"or by raising"},
		},
		{
			name:      "malformed burn",
			burn:      "soon",
			wantTexts: []string{"not a duration this chart can order"},
		},
		{
			name:      "negative burn",
			burn:      "-2s",
			wantTexts: []string{"is negative"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				warmupServiceValues(t, vals, "catalog")["warmup"] = burnValues(tc.burn)
				if tc.mutate != nil {
					tc.mutate(t, vals)
				}
			})
			for _, want := range tc.wantTexts {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("render error = %v, want it to contain %q", err, want)
				}
			}
			for _, unwanted := range tc.wantAbsent {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("render error = %v, want it NOT to contain %q", err, unwanted)
				}
			}
			if !strings.Contains(err.Error(), "catalog.warmup.startupBurn") {
				t.Errorf("render error = %v, want it to name the offending value's own path", err)
			}
			if !strings.Contains(err.Error(), "templates/_warmup.tpl") {
				t.Errorf("render error = %v, want it to name templates/_warmup.tpl, the file holding the guard", err)
			}
		})
	}

	// Every rejection must also name BOTH candidate budgets with their
	// arithmetic spelled out and say which one governed, so an operator
	// can see why 12s and not 85s -- and is never tempted to widen a
	// probe to buy the burn room.
	err := renderChartExpectingError(t, func(vals map[string]any) {
		warmupServiceValues(t, vals, "catalog")["warmup"] = burnValues("4s")
	})
	for _, want := range []string{
		"catalog.probes.readiness = initialDelaySeconds 2 + (failureThreshold 3 - 1) x periodSeconds 5 = 12s",
		"catalog.probes.liveness = initialDelaySeconds 65 + (failureThreshold 3 - 1) x periodSeconds 10 = 85s",
		"tighter of the two governs",
		"Do NOT widen a probe",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("render error = %v, want it to contain %q", err, want)
		}
	}

	// Every case above mutates catalog, so the bound has to be shown
	// wired for each dialled service in its own right: a guard reached
	// for one service only would pass all of them.
	for _, service := range []string{"frontend", "catalog", "checkout"} {
		t.Run("over budget on "+service, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				warmupServiceValues(t, vals, service)["warmup"] = burnValues("4s")
			})
			for _, want := range []string{
				service + ".warmup.startupBurn",
				service + ".probes.readiness = initialDelaySeconds 2 + (failureThreshold 3 - 1) x periodSeconds 5 = 12s",
				"16s of wall clock",
				"templates/_warmup.tpl",
			} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("render error = %v, want it to contain %q", err, want)
				}
			}
		})
	}
}

// TestLoadEmbeddedChart_WarmupStartupBurnOnADialThatIsOff is the matrix's
// dial-off row: a burn configured on a service whose dial is off wires
// nothing and burns nothing -- today's rule for every warm-up key -- but
// its SHAPE is still checked, so a value that could never work is
// reported when it is written rather than the first time the dial is
// switched on.
func TestLoadEmbeddedChart_WarmupStartupBurnOnADialThatIsOff(t *testing.T) {
	// A burn far past any budget renders, because nothing reads it.
	rendered := renderChartWithValues(t, func(vals map[string]any) {
		w, ok := warmupServiceValues(t, vals, "catalog")["warmup"].(map[string]any)
		if !ok {
			t.Fatalf("values[catalog].warmup is not the map values.yaml ships")
		}
		w["startupBurn"] = "600s"
	})
	if content := findRenderedFile(t, rendered, "warmup-configmap.yaml"); strings.TrimSpace(content) != "" {
		t.Errorf("warmup-configmap.yaml renders %q with the dial off, want nothing at all", content)
	}
	dep := warmupDeployment(t, rendered, "catalog")
	if slices.Contains(dep.Spec.Template.Spec.Containers[0].Args, "--warmup-config") {
		t.Errorf("catalog carries --warmup-config with its dial off")
	}

	// A malformed value still fails, though.
	for _, tc := range []struct {
		name     string
		value    any
		wantText string
	}{
		{"malformed", "soon", "not a duration this chart can order"},
		{"negative", "-1s", "is negative"},
		// A YAML false/no/off is falsey but is NOT a duration, so a
		// truthiness test would skip the shape check entirely and hand
		// the string "false" to the pod, which rejects it at startup --
		// a crash loop instead of this render failure.
		{"falsey but not a duration", false, "not a duration string"},
		{"a number", 2, "not a duration string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				w, ok := warmupServiceValues(t, vals, "catalog")["warmup"].(map[string]any)
				if !ok {
					t.Fatalf("values[catalog].warmup is not the map values.yaml ships")
				}
				w["startupBurn"] = tc.value
			})
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("render error = %v, want it to explain %q", err, tc.wantText)
			}
			if !strings.Contains(err.Error(), "catalog.warmup.startupBurn") {
				t.Errorf("render error = %v, want it to name the offending key", err)
			}
		})
	}

	// The same hole pre-existed on startupDelay, and the fix covers both.
	err := renderChartExpectingError(t, func(vals map[string]any) {
		w, ok := warmupServiceValues(t, vals, "catalog")["warmup"].(map[string]any)
		if !ok {
			t.Fatalf("values[catalog].warmup is not the map values.yaml ships")
		}
		w["startupDelay"] = false
	})
	if !strings.Contains(err.Error(), "catalog.warmup.startupDelay") {
		t.Errorf("render error = %v, want a falsey non-string startupDelay refused by name too", err)
	}
}

// TestLoadEmbeddedChart_ProbeBlockFailures covers the shapes the guard
// handles but nothing exercised. These are the cases that matter most
// now that the six probe fields are load-bearing chart values: without
// the per-service shape check an absent `probes` block is a raw Helm
// nil-pointer error naming an expression, and a dropped failureThreshold
// renders an EMPTY field that Helm reports as a successful render and the
// API server rejects afterwards.
//
// Every case runs with the dial OFF, because the shape check must not
// depend on a dial or a burn being configured at all.
func TestLoadEmbeddedChart_ProbeBlockFailures(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(t *testing.T, vals map[string]any)
		wantText string
	}{
		{
			name:     "probes absent entirely",
			mutate:   func(t *testing.T, vals map[string]any) { delete(warmupServiceValues(t, vals, "catalog"), "probes") },
			wantText: "catalog.probes is not set",
		},
		{
			name:     "probes is a scalar",
			mutate:   func(t *testing.T, vals map[string]any) { warmupServiceValues(t, vals, "catalog")["probes"] = 12 },
			wantText: "not a mapping of `readiness` and `liveness`",
		},
		{
			name:     "readiness block missing",
			mutate:   func(t *testing.T, vals map[string]any) { delete(probeValues(t, vals, "catalog"), "readiness") },
			wantText: "has no `readiness` block",
		},
		{
			name:     "liveness block missing",
			mutate:   func(t *testing.T, vals map[string]any) { delete(probeValues(t, vals, "catalog"), "liveness") },
			wantText: "has no `liveness` block",
		},
		{
			name:     "a probe is a scalar",
			mutate:   func(t *testing.T, vals map[string]any) { probeValues(t, vals, "catalog")["liveness"] = 65 },
			wantText: "catalog.probes.liveness is a",
		},
		{
			name:     "an unknown probe key",
			mutate:   func(t *testing.T, vals map[string]any) { probeValues(t, vals, "catalog")["startup"] = map[string]any{} },
			wantText: "catalog.probes has an unknown key \"startup\"",
		},
		{
			name: "an unknown field inside a probe",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "catalog", "readiness")["timeoutSeconds"] = 1
			},
			wantText: "unknown key \"timeoutSeconds\"",
		},
		{
			name: "failureThreshold dropped",
			mutate: func(t *testing.T, vals map[string]any) {
				delete(probeBlockValues(t, vals, "catalog", "readiness"), "failureThreshold")
			},
			wantText: "catalog.probes.readiness.failureThreshold is not set",
		},
		{
			name: "a negative initialDelaySeconds",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "catalog", "readiness")["initialDelaySeconds"] = -1
			},
			wantText: "below its minimum of 0",
		},
		{
			name: "a zero periodSeconds",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "catalog", "readiness")["periodSeconds"] = 0
			},
			wantText: "below its minimum of 1",
		},
		{
			name: "a zero failureThreshold",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "catalog", "liveness")["failureThreshold"] = 0
			},
			wantText: "below its minimum of 1",
		},
		{
			name: "a quoted probe field",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "catalog", "readiness")["periodSeconds"] = "5"
			},
			wantText: "is a string, not a whole number",
		},
		{
			name: "a fractional probe field",
			mutate: func(t *testing.T, vals map[string]any) {
				probeBlockValues(t, vals, "catalog", "readiness")["periodSeconds"] = 2.5
			},
			wantText: "is not a whole number",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) { tc.mutate(t, vals) })
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("render error = %v, want it to explain %q", err, tc.wantText)
			}
			if !namesAGuardFile(err.Error()) {
				t.Errorf("render error = %v, want it to name the file holding a guard -- not a raw Helm nil-pointer naming an expression", err)
			}
		})
	}

	// The check is wired per service, from each Deployment template's own
	// include, so it has to be shown wired for each of the three: every
	// case above mutates catalog, which means deleting the
	// validateProbes include from frontend-deployment.yaml or
	// checkout-deployment.yaml would leave all of them green while that
	// service's probes rendered a raw nil-pointer error instead.
	for _, service := range []string{"frontend", "catalog", "checkout"} {
		t.Run("probes absent on "+service, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				delete(warmupServiceValues(t, vals, service), "probes")
			})
			if want := service + ".probes is not set"; !strings.Contains(err.Error(), want) {
				t.Errorf("render error = %v, want it to explain %q", err, want)
			}
			if !namesAGuardFile(err.Error()) {
				t.Errorf("render error = %v, want it to name the file holding a guard", err)
			}
		})
	}
}

// namesAGuardFile reports whether a render failure names one of the two
// templates that guard the services' `probes` blocks.
//
// Either is correct, and which one fires is not this chart's to decide: two
// guards read those blocks, for two different quantities -- the startup
// burn against a startup deadline (_warmup.tpl, AD-26) and the latency
// fault's magnitude against a per-probe timeout (_fault.tpl, AD-14) -- and
// whichever template Helm renders first reports the failure. The property
// these tests were written to pin survives either way: a NAMED failure from
// the file holding a guard, rather than a raw nil-pointer error naming an
// expression in whichever Deployment happened to render first. The checks
// are duplicated on purpose; a bound must not depend on another guard
// having run, and _fault.tpl covers a service (orders) that _warmup.tpl
// never sees.
func namesAGuardFile(msg string) bool {
	return strings.Contains(msg, "templates/_warmup.tpl") || strings.Contains(msg, "templates/_fault.tpl")
}

// TestLoadEmbeddedChart_LivenessDelayCoversItsStartupRetryChain pins the
// agreement between each dialled service's rendered liveness
// initialDelaySeconds and the worst-case startup budget its own template
// comment reasons about ("65s + 2*10s = 85s of runway, 25s of margin past
// that 60s worst case"). Those figures are overridable values now, so
// without this the comment can be contradicted by a values edit with
// nothing failing -- and the failure mode is the one epic-2 Finding A and
// epic-3 Finding A both were: a pod restarted mid-retry on a dependency
// that was only ever slow.
//
// The worst case is computed from startup.StepTimeout and the number of
// steps each binary runs, not typed in, so a change to that constant
// moves this bound with it.
func TestLoadEmbeddedChart_LivenessDelayCoversItsStartupRetryChain(t *testing.T) {
	rendered := renderChart(t)

	// cmd/catalog runs two startup.Retry steps (prepare postgres schema,
	// then seed); cmd/checkout runs two (connect to nats, then ensure the
	// jetstream stream). cmd/frontend runs none -- it waits on nothing
	// before serving.
	steps := map[string]int{"frontend": 0, "catalog": 2, "checkout": 2}
	for service, n := range steps {
		t.Run(service, func(t *testing.T) {
			worstCase := time.Duration(n) * startup.StepTimeout
			_, liveness := probeTimings(t, rendered, service)
			got := time.Duration(liveness.InitialDelaySeconds) * time.Second
			if got < worstCase {
				t.Errorf("%s livenessProbe.initialDelaySeconds = %s, want at least the %s worst case of its %d startup.Retry step(s) at startup.StepTimeout = %s: a shorter delay restarts the pod mid-retry on a dependency that was only ever slow (epic-2 retro Finding A), which is exactly what that probe's own comment in the template reasons about", service, got, worstCase, n, startup.StepTimeout)
			}
		})
	}
}

// TestLoadEmbeddedChart_WarmupBurnCPULimitFailures covers the divisor's
// own failure modes. An absent or zero CPU limit is refused rather than
// defaulted: with no limit there is no CPU-seconds-to-wall-clock
// conversion, and inventing one would hide an unbounded burn behind a
// guard that looks like it ran.
func TestLoadEmbeddedChart_WarmupBurnCPULimitFailures(t *testing.T) {
	cases := []struct {
		name     string
		cpu      any
		drop     bool
		wantText string
	}{
		{name: "limit removed", drop: true, wantText: "is not set"},
		{name: "zero limit", cpu: "0", wantText: "is zero"},
		{name: "unconvertible limit", cpu: "250n", wantText: "not a CPU quantity this chart can convert"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := renderChartExpectingError(t, func(vals map[string]any) {
				warmupServiceValues(t, vals, "catalog")["warmup"] = burnValues("1s")
				if tc.drop {
					res := warmupServiceValues(t, vals, "catalog")["resources"].(map[string]any)
					delete(res["limits"].(map[string]any), "cpu")
					return
				}
				cpuLimit(t, vals, "catalog", tc.cpu)
			})
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("render error = %v, want it to explain %q", err, tc.wantText)
			}
			if !strings.Contains(err.Error(), "catalog.resources.limits.cpu") {
				t.Errorf("render error = %v, want it to name the offending value", err)
			}
			if !strings.Contains(err.Error(), "templates/_warmup.tpl") {
				t.Errorf("render error = %v, want it to name the file holding the guard", err)
			}
		})
	}
}
