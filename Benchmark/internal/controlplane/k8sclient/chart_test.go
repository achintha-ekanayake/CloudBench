package k8sclient

import (
	"fmt"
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
		"frontend": {latencyP99Ms: 200, errorRateMax: 0.01, cpuMillicores: 250, memoryMiB: 128},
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
	} `json:"scrape_configs"`
}

// TestLoadEmbeddedChart_PrometheusScrapeConfig closes the exact gap this
// story exists to prevent: TestLoadEmbeddedChart_RendersWithoutError only
// proves prometheus-config.yaml parses as valid YAML, not that each
// job_name is paired with its own service's host:port -- a swapped or
// misspelled target would otherwise render cleanly and pass every other
// test, silently breaking per-service metric attribution in a live
// Prometheus.
func TestLoadEmbeddedChart_PrometheusScrapeConfig(t *testing.T) {
	rendered := renderChart(t)
	content := findRenderedFile(t, rendered, "prometheus-config.yaml")

	var cm prometheusConfigMapShape
	if err := yaml.Unmarshal([]byte(content), &cm); err != nil {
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

	// Story 4.2: global.scrape_interval must be 5s, not Story 4.1's
	// original 15s -- get_metrics()'s 10s rate()/histogram_quantile window
	// needs at least 2 samples inside it to compute anything, which 15s
	// almost never provides. A regression back to 15s would silently break
	// get_metrics() for real, so this is pinned here alongside the
	// existing job/target assertions below.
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

	wantArgs := []string{"--addr", ":8090", "--cri-socket", "unix:///run/containerd/containerd.sock"}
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
