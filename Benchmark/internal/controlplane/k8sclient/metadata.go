package k8sclient

import (
	"context"
	"fmt"
	"strings"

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

// IsDomainService reports whether svc is a domain service (Kind == "") as
// opposed to a datastore (Kind == "datastore") -- the one predicate every
// caller that needs to distinguish the two should share, rather than each
// hardcoding its own (possibly inverted) literal check.
func (svc ServiceEntry) IsDomainService() bool {
	return svc.Kind == ""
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

// Validate implements AD-22's four structural-consistency rules over an
// already-loaded Metadata value, checked in this order because each later
// check builds on the ones before it holding (spec Design Notes):
//
//  1. no two services[] entries share a name;
//  2. every non-"datastore" entry (a domain service) has both slo and
//     resources;
//  3. every dependencies[].from/.to resolves to a declared services[].name;
//  4. the subgraph formed by sync/async dependency edges alone contains no
//     cycle -- db/cache edges are terminal per AD-22 and never participate.
//
// It returns on the first violation found, not an accumulated report (spec
// Design Notes/epics.md AC), with an error naming the specific offending
// entry or edge. A nil return means the declaration is internally
// consistent; it says nothing about whether the values themselves are
// sensible beyond that (e.g. SLO/resource ranges are out of scope, per the
// spec's Never section).
func (m Metadata) Validate() error {
	// Rule 1: no duplicate services[].name. Also builds the name set rule
	// 2/3 need -- an unambiguous name-to-entry mapping is only possible
	// once duplicates are ruled out.
	known := make(map[string]bool, len(m.Services))
	for _, svc := range m.Services {
		if known[svc.Name] {
			return fmt.Errorf("validate metadata: duplicate service name %q", svc.Name)
		}
		known[svc.Name] = true
	}

	// Rule 2: every domain service (i.e. every entry that isn't
	// kind:datastore) declares both slo and resources.
	for _, svc := range m.Services {
		if !svc.IsDomainService() {
			continue
		}
		if svc.SLO == nil {
			return fmt.Errorf("validate metadata: service %q is missing slo", svc.Name)
		}
		if svc.Resources == nil {
			return fmt.Errorf("validate metadata: service %q is missing resources", svc.Name)
		}
	}

	// Rule 3: every dependency edge's endpoints resolve to a declared
	// service name, and its kind is one of the four AD-12 recognizes. The
	// kind check isn't one of AD-22's four enumerated rules by name, but
	// belongs here regardless: rule 4 below silently treats anything that
	// isn't literally "sync" or "async" as terminal (the same bucket as
	// db/cache), so a typo'd kind (e.g. "snyc") would otherwise pass
	// unflagged instead of participating in cycle detection as intended --
	// a malformed edge kind is exactly the kind of "malformed Metadata"
	// this story exists to catch.
	for _, dep := range m.Dependencies {
		if !known[dep.From] {
			return fmt.Errorf("validate metadata: dependency %s->%s (kind %q): %q does not match any declared service", dep.From, dep.To, dep.Kind, dep.From)
		}
		if !known[dep.To] {
			return fmt.Errorf("validate metadata: dependency %s->%s (kind %q): %q does not match any declared service", dep.From, dep.To, dep.Kind, dep.To)
		}
		switch dep.Kind {
		case "sync", "async", "db", "cache":
		default:
			return fmt.Errorf("validate metadata: dependency %s->%s: kind %q is not one of sync/async/db/cache", dep.From, dep.To, dep.Kind)
		}
	}

	// Rule 4: no cycle in the sync/async subgraph. db/cache edges are
	// AD-22's "terminal" edges (a datastore has no outgoing edges of its
	// own in this schema) and are deliberately excluded from the
	// adjacency below -- they can't participate in a call-graph cycle.
	adjacency := make(map[string][]cycleEdge, len(m.Services))
	for _, dep := range m.Dependencies {
		if dep.Kind != "sync" && dep.Kind != "async" {
			continue
		}
		adjacency[dep.From] = append(adjacency[dep.From], cycleEdge{to: dep.To, kind: dep.Kind})
	}

	order := make([]string, len(m.Services))
	for i, svc := range m.Services {
		order[i] = svc.Name
	}

	if start, cycle := findCycle(order, adjacency); len(cycle) > 0 {
		return fmt.Errorf("validate metadata: dependency cycle detected:\n%s", renderCycle(start, cycle))
	}

	return nil
}

// cycleEdge is one sync/async dependency edge as rule 4's cycle graph
// carries it: the service the edge points at, plus the edge's own kind, so
// a detected cycle can be reported as the actual path rather than as a
// single service name. The kind is carried for the error message alone --
// rule 4 treats sync and async identically when deciding whether a cycle
// exists (AD-22: both are call-graph edges; only db/cache are terminal).
type cycleEdge struct {
	to   string
	kind string
}

// findCycle runs a three-color DFS cycle check over adjacency, visiting
// roots in order (Metadata's own services declaration order, so which
// cycle is reported is deterministic rather than depending on Go's
// randomized map iteration). It returns the service the cycle closes on
// and the ordered edges that walk it back to that service, or ("", nil) if
// the graph (restricted to sync/async edges by the caller) is acyclic.
//
// The returned path is the cycle itself, not the route the DFS took to
// reach it: any prefix of the search path that merely leads into the cycle
// without being part of it is trimmed off, so the first element's source is
// always the returned start service.
func findCycle(order []string, adjacency map[string][]cycleEdge) (string, []cycleEdge) {
	const (
		white = iota // not yet visited
		gray         // on the current DFS path
		black        // fully explored, no cycle found through it
	)
	color := make(map[string]int, len(order))

	// path is the edges taken to reach the node currently being visited.
	// Every gray node but the current root was entered through one of
	// them, which is what lets the cycle be cut out of it below.
	var path []cycleEdge

	var visit func(node string) (string, []cycleEdge)
	visit = func(node string) (string, []cycleEdge) {
		color[node] = gray
		for _, edge := range adjacency[node] {
			switch color[edge.to] {
			case gray:
				// A gray target is by definition on the current path, so
				// the cycle is the slice of path from just after the edge
				// that entered it, plus this closing edge. A root is on the
				// path without having been entered by any edge, in which
				// case the whole path is already the cycle.
				cycle := path
				for i, taken := range path {
					if taken.to == edge.to {
						cycle = path[i+1:]
						break
					}
				}
				return edge.to, append(append([]cycleEdge{}, cycle...), edge)
			case white:
				path = append(path, edge)
				if start, found := visit(edge.to); start != "" {
					return start, found
				}
				path = path[:len(path)-1]
			}
		}
		color[node] = black
		return "", nil
	}

	for _, node := range order {
		if color[node] == white {
			if start, found := visit(node); start != "" {
				return start, found
			}
		}
	}
	return "", nil
}

// renderCycle draws a detected cycle as the path it actually is, one edge
// per line with its kind on the arrow, because the service name alone (what
// this error used to carry) leaves an operator to rediscover the path by
// hand -- fine on a three-service graph, not on a real topology. Arrows are
// padded to a common width so the service names line up in a column.
func renderCycle(start string, cycle []cycleEdge) string {
	widest := 0
	for _, edge := range cycle {
		if n := len(edge.kind); n > widest {
			widest = n
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "  %s", start)
	for _, edge := range cycle {
		fmt.Fprintf(&b, "\n    --%s-->%s %s", edge.kind, strings.Repeat(" ", widest-len(edge.kind)), edge.to)
	}
	return b.String()
}
