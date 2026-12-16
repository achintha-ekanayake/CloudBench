package k8sclient

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"

	helmchart "cloudbench/deploy/helm"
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

// validSLO/validResources are shared fixtures for Validate tests below that
// need a domain service entry to be otherwise well-formed, so each test
// isolates exactly the one AD-22 rule it's exercising.
var (
	validSLO       = &SLO{LatencyP99Ms: 200, ErrorRateMax: 0.01}
	validResources = &Resources{CPUMillicores: 250, MemoryMiB: 128}
)

// TestValidate_DuplicateServiceName covers AD-22 rule 1: two services[]
// entries sharing a name.
func TestValidate_DuplicateServiceName(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "frontend", SLO: validSLO, Resources: validResources},
			{Name: "frontend", SLO: validSLO, Resources: validResources},
		},
	}

	err := m.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want an error for a duplicate service name")
	}
	if !strings.Contains(err.Error(), "frontend") {
		t.Fatalf("error = %q, want it to name the duplicated service %q", err.Error(), "frontend")
	}
}

// TestValidate_DomainServiceMissingSLO covers AD-22 rule 2's slo half: a
// non-datastore entry with no slo.
func TestValidate_DomainServiceMissingSLO(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "checkout", Resources: validResources},
		},
	}

	err := m.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want an error for a domain service missing slo")
	}
	if !strings.Contains(err.Error(), "checkout") {
		t.Fatalf("error = %q, want it to name the offending service %q", err.Error(), "checkout")
	}
}

// TestValidate_DomainServiceMissingResources covers AD-22 rule 2's
// resources half: a non-datastore entry with no resources.
func TestValidate_DomainServiceMissingResources(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "checkout", SLO: validSLO},
		},
	}

	err := m.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want an error for a domain service missing resources")
	}
	if !strings.Contains(err.Error(), "checkout") {
		t.Fatalf("error = %q, want it to name the offending service %q", err.Error(), "checkout")
	}
}

// TestValidate_DatastoreWithoutSLOOrResourcesIsFine covers the flip side of
// rule 2: a kind:datastore entry is exempt from needing slo/resources
// (AD-22 only requires them for domain services).
func TestValidate_DatastoreWithoutSLOOrResourcesIsFine(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "postgres-catalog", Kind: "datastore"},
		},
	}

	if err := m.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil for a datastore entry with no slo/resources", err)
	}
}

// TestValidate_DanglingDependencyFrom covers AD-22 rule 3: a
// dependencies[].from that doesn't match any declared services[].name.
func TestValidate_DanglingDependencyFrom(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "postgres-catalog", Kind: "datastore"},
		},
		Dependencies: []DependencyEdge{
			{From: "ghost", To: "postgres-catalog", Kind: "db"},
		},
	}

	err := m.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want an error for a dangling dependency .from")
	}
	if !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("error = %q, want it to name the unresolved endpoint %q", err.Error(), "ghost")
	}
}

// TestValidate_DanglingDependencyTo covers AD-22 rule 3's .to half.
func TestValidate_DanglingDependencyTo(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "catalog", SLO: validSLO, Resources: validResources},
		},
		Dependencies: []DependencyEdge{
			{From: "catalog", To: "ghost", Kind: "sync"},
		},
	}

	err := m.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want an error for a dangling dependency .to")
	}
	if !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("error = %q, want it to name the unresolved endpoint %q", err.Error(), "ghost")
	}
}

// TestDependencyCycle_SyncAsyncCycle covers AD-22 rule 4 as amended: a cycle
// in the sync/async dependency subgraph is detected and reported, and is
// explicitly NOT a validation failure. Uses the spec's own example
// (checkout -> orders async, orders -> checkout sync) -- which is also a
// perfectly workable production topology, since NATS decouples the async
// leg, and which is exactly why refusing to start on it was wrong.
func TestDependencyCycle_SyncAsyncCycle(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "checkout", SLO: validSLO, Resources: validResources},
			{Name: "orders", SLO: validSLO, Resources: validResources},
		},
		Dependencies: []DependencyEdge{
			{From: "checkout", To: "orders", Kind: "async"},
			{From: "orders", To: "checkout", Kind: "sync"},
		},
	}

	if err := m.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil -- a cycle is reported, not rejected", err)
	}
	if got := m.DependencyCycle(); got == "" {
		t.Fatal("DependencyCycle() = \"\", want the cycle to be reported")
	}
}

// TestDependencyCycle_NamesTheWholePath pins what the cycle report says, not
// just that it says something. It used to carry one service name ("involves
// service %q"), which on anything bigger than a toy graph leaves the reader
// to rediscover the path themselves -- and which name it picked depended on
// services[] declaration order, so two orderings of the same declaration
// blamed different services.
func TestDependencyCycle_NamesTheWholePath(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "frontend", SLO: validSLO, Resources: validResources},
			{Name: "catalog", SLO: validSLO, Resources: validResources},
			{Name: "checkout", SLO: validSLO, Resources: validResources},
		},
		Dependencies: []DependencyEdge{
			{From: "frontend", To: "catalog", Kind: "sync"},
			{From: "catalog", To: "checkout", Kind: "async"},
			{From: "checkout", To: "frontend", Kind: "sync"},
		},
	}

	want := "  frontend\n" +
		"    --sync-->  catalog\n" +
		"    --async--> checkout\n" +
		"    --sync-->  frontend"
	if got := m.DependencyCycle(); got != want {
		t.Errorf("DependencyCycle() =\n%s\nwant\n%s", got, want)
	}
}

// TestDependencyCycle_TrimsTheRouteIntoTheCycle guards the one thing that is
// easy to get wrong when reporting a path instead of a name: the DFS reaches
// the cycle through "frontend", which is not itself on the cycle, so that
// leading edge must not appear in the reported path. A report that showed it
// would be describing a three-service loop that doesn't exist.
func TestDependencyCycle_TrimsTheRouteIntoTheCycle(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "frontend", SLO: validSLO, Resources: validResources},
			{Name: "catalog", SLO: validSLO, Resources: validResources},
			{Name: "checkout", SLO: validSLO, Resources: validResources},
		},
		Dependencies: []DependencyEdge{
			{From: "frontend", To: "catalog", Kind: "sync"}, // route in, not on the cycle
			{From: "catalog", To: "checkout", Kind: "sync"},
			{From: "checkout", To: "catalog", Kind: "sync"},
		},
	}

	want := "  catalog\n" +
		"    --sync--> checkout\n" +
		"    --sync--> catalog"
	if got := m.DependencyCycle(); got != want {
		t.Errorf("DependencyCycle() =\n%s\nwant\n%s", got, want)
	}
}

// TestValidate_DbEdgeNeverClosesACycle covers the I/O matrix's
// "cycle-looking but not" row: a db/cache edge and a sync/async edge
// together look like a two-node loop (catalog -> postgres-catalog db,
// postgres-catalog -> catalog sync), but db edges are excluded from the
// cycle graph entirely (AD-22: terminal, no outgoing edges of their own),
// so what's left is a single sync edge -- not a cycle by itself. This is a
// behavior check on rule 4's exclusion, not a new rule.
func TestValidate_DbEdgeNeverClosesACycle(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "catalog", SLO: validSLO, Resources: validResources},
			{Name: "postgres-catalog", Kind: "datastore"},
		},
		Dependencies: []DependencyEdge{
			{From: "catalog", To: "postgres-catalog", Kind: "db"},
			{From: "postgres-catalog", To: "catalog", Kind: "sync"},
		},
	}

	if err := m.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}
	if got := m.DependencyCycle(); got != "" {
		t.Errorf("DependencyCycle() =\n%s\nwant \"\" -- the db edge must not count toward the cycle graph", got)
	}
}

// TestValidate_UnrecognizedDependencyKind covers a dependency edge whose
// kind is none of sync/async/db/cache (e.g. a typo like "snyc") -- without
// this check, rule 4's cycle graph would silently treat it as terminal
// (the same bucket as db/cache) and never flag it, since only literal
// "sync"/"async" values are added to the adjacency.
func TestValidate_UnrecognizedDependencyKind(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "catalog", SLO: validSLO, Resources: validResources},
			{Name: "checkout", SLO: validSLO, Resources: validResources},
		},
		Dependencies: []DependencyEdge{
			{From: "catalog", To: "checkout", Kind: "snyc"},
		},
	}

	err := m.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want an error for an unrecognized dependency kind")
	}
	if !strings.Contains(err.Error(), "snyc") {
		t.Fatalf("error = %q, want it to name the offending kind %q", err.Error(), "snyc")
	}
}

// TestValidate_SelfLoopIsACycle covers a dependency edge whose from/to are
// the same service (e.g. a copy-paste mistake) with a sync/async kind --
// trivially a cycle, and the three-color DFS must catch it the same way it
// catches any other cycle (revisiting a still-gray node) -- and, as of the
// 2026-12-16 amendment, reports rather than rejects it. A self-loop is how a
// service that re-enqueues its own work declares itself, so it is
// indistinguishable from a legitimate declaration; it is also the likeliest
// copy-paste slip in a dependency list, which is why the report has to be
// legible rather than why startup has to fail.
func TestDependencyCycle_SelfLoopIsACycle(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "catalog", SLO: validSLO, Resources: validResources},
		},
		Dependencies: []DependencyEdge{
			{From: "catalog", To: "catalog", Kind: "sync"},
		},
	}

	if err := m.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil -- a self-loop is reported, not rejected", err)
	}
	want := "  catalog\n    --sync--> catalog"
	if got := m.DependencyCycle(); got != want {
		t.Errorf("DependencyCycle() =\n%s\nwant\n%s", got, want)
	}
}

// TestValidate_FirstViolationWins covers the documented "return on first
// violation, in rule order" behavior with a Metadata that violates two
// rules at once (a duplicate service name, rule 1, and a dangling
// dependency reference, rule 3): the error must be rule 1's, confirming
// the implementation honors the documented precedence rather than an
// arbitrary or reordered check.
func TestValidate_FirstViolationWins(t *testing.T) {
	m := Metadata{
		Services: []ServiceEntry{
			{Name: "catalog", SLO: validSLO, Resources: validResources},
			{Name: "catalog", SLO: validSLO, Resources: validResources},
		},
		Dependencies: []DependencyEdge{
			{From: "catalog", To: "ghost", Kind: "sync"},
		},
	}

	err := m.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("error = %q, want rule 1's duplicate-name error to win over rule 3's dangling-reference error", err.Error())
	}
}

// TestLoadMetadata_AgainstRenderedChart is Epic 3 retro Finding C: every
// other LoadMetadata test feeds it a hand-built corev1.ConfigMap fixture,
// and TestValidate_HappyPath_RealShippedMetadata below reads
// files/metadata.yaml directly -- neither proves LoadMetadata's actual
// Get/key-lookup path (metadataConfigMapName/metadataConfigMapKey) agrees
// with what the Helm chart in deploy/helm/cloudbench-benchmark actually
// renders as the "cloudbench-metadata" ConfigMap. This test renders the
// real chart (the same renderChart/findRenderedFile helpers
// TestLoadEmbeddedChart_MetadataConfigMap in chart_test.go uses), builds a
// fake ConfigMap from that literal rendered output, and drives it through
// LoadMetadata for real -- so a rename of the ConfigMap's name or data key
// on either side (chart template vs. LoadMetadata's constants) would fail
// here even though every other test in this file would still pass.
func TestLoadMetadata_AgainstRenderedChart(t *testing.T) {
	rendered := renderChart(t)
	content := findRenderedFile(t, rendered, "metadata-configmap.yaml")

	var cm corev1.ConfigMap
	if err := yaml.Unmarshal([]byte(content), &cm); err != nil {
		t.Fatalf("unmarshal rendered metadata-configmap.yaml: %v", err)
	}
	if cm.Name != metadataConfigMapName {
		t.Fatalf("rendered ConfigMap name = %q, want %q (LoadMetadata's own constant)", cm.Name, metadataConfigMapName)
	}
	if _, ok := cm.Data[metadataConfigMapKey]; !ok {
		t.Fatalf("rendered ConfigMap data has no %q key (LoadMetadata's own constant); keys = %v", metadataConfigMapKey, keysOf(cm.Data))
	}

	// The rendered manifest's metadata.namespace is empty (it inherits the
	// release namespace at install time, per TestLoadEmbeddedChart_
	// AllResourcesAreNamespaceScoped) -- set it explicitly so the fake
	// clientset's namespaced Get (LoadMetadata's own client.CoreV1().
	// ConfigMaps(namespace).Get) can find it, matching how a real install
	// places it in Namespace.
	cm.Namespace = Namespace

	client := fake.NewSimpleClientset(&cm)

	got, err := LoadMetadata(context.Background(), client, Namespace)
	if err != nil {
		t.Fatalf("LoadMetadata() against the rendered chart's ConfigMap error = %v, want nil", err)
	}
	if len(got.Services) == 0 {
		t.Fatal("LoadMetadata() against the rendered chart's ConfigMap returned no services, want AD-12's worked example")
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("Validate() on Metadata loaded from the rendered chart error = %v, want nil", err)
	}
}

// TestDomainServiceListsStayConsistent is Epic 3 retro Finding D: scale.go's
// scalableServices and status.go's componentDeployments are two
// independently-maintained lists of service/Deployment names (logged as a
// known, deliberate drift risk in deferred-work.md -- the spec's own
// Design Notes chose not to factor them into one canonical list). Rather
// than the larger architectural unification (explicitly deferred to a
// human/architect call, mirroring Epic 2 retro item 6's same choice), this
// is the lighter guard: it doesn't force the two lists to be identical
// (componentDeployments deliberately also monitors "control-plane", which
// is never a scale() target, and deliberately omits "catalog"/"checkout"/
// "orders", which aren't monitored for lifecycle status), but it does pin
// the two invariants that must hold for the lists to still make sense
// together, so a future rename/addition to either list -- or to the real
// shipped metadata.yaml -- can't silently drift without a test failing:
//  1. scalableServices' four names are exactly the real shipped
//     files/metadata.yaml's non-datastore (domain) service names.
//  2. every componentDeployments entry is either "control-plane" or a
//     member of scalableServices -- i.e. it never names a Deployment that
//     doesn't exist under either list's own reasoning.
func TestDomainServiceListsStayConsistent(t *testing.T) {
	raw, err := helmchart.ChartFS.ReadFile(helmchart.ChartDir + "/files/metadata.yaml")
	if err != nil {
		t.Fatalf("read embedded files/metadata.yaml: %v", err)
	}
	var m Metadata
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal embedded files/metadata.yaml: %v", err)
	}

	wantDomainServices := map[string]bool{}
	for _, svc := range m.Services {
		if svc.Kind == "datastore" {
			continue
		}
		wantDomainServices[svc.Name] = true
	}

	if len(scalableServices) != len(wantDomainServices) {
		t.Errorf("scalableServices has %d entries, want %d (metadata.yaml's domain services: %v)", len(scalableServices), len(wantDomainServices), keysOfBoolMap(wantDomainServices))
	}
	for name := range wantDomainServices {
		if !scalableServices[name] {
			t.Errorf("scalableServices is missing %q, which metadata.yaml declares as a domain service", name)
		}
	}
	for name := range scalableServices {
		if !wantDomainServices[name] {
			t.Errorf("scalableServices has %q, which metadata.yaml does not declare as a domain service", name)
		}
	}

	for _, name := range componentDeployments {
		if name == "control-plane" {
			continue
		}
		if !scalableServices[name] {
			t.Errorf("componentDeployments has %q, which is neither %q nor a member of scalableServices", name, "control-plane")
		}
	}
}

func keysOfBoolMap(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// TestValidate_HappyPath_RealShippedMetadata is a self-consistency check
// that Story 3.1's own shipped files/metadata.yaml (AD-12's example,
// embedded into the control-plane binary via helmchart.ChartFS) is itself
// valid per AD-22.
func TestValidate_HappyPath_RealShippedMetadata(t *testing.T) {
	raw, err := helmchart.ChartFS.ReadFile(helmchart.ChartDir + "/files/metadata.yaml")
	if err != nil {
		t.Fatalf("read embedded files/metadata.yaml: %v", err)
	}

	var m Metadata
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal embedded files/metadata.yaml: %v", err)
	}

	if err := m.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil for the real shipped metadata.yaml", err)
	}
}
