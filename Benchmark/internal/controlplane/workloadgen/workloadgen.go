// Package workloadgen implements the Workload port's start()/stop()/
// get_status() operations (AD-2, Story 5.1): a rate-limited HTTP load
// generator that issues POST requests against frontend's /orders endpoint
// (AD-2's Workload-to-frontend binding -- the target is always literally
// "frontend", never parameterized by service_id per the spec's Never
// section).
package workloadgen

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// State is get_status()'s own real running/stopped state -- the
// generator's actual goroutine state, never a derived health/readiness
// label (the spec's Never section: "No derived health/state label beyond
// the generator's own real running/stopped state"). Mirrors
// k8sclient.LifecycleState's string-constant pattern
// (internal/controlplane/k8sclient/status.go), and the spec's Design
// Notes' choice to reuse Lifecycle's own "state" field name/value
// vocabulary for Workload's analogous concept.
type State string

const (
	// StateStopped is a fresh Generator's initial state, and the state
	// Stop() leaves it in.
	StateStopped State = "stopped"
	// StateRunning is the state Start() leaves it in.
	StateRunning State = "running"
)

// defaultRate is the fixed interval between request ticks until Story
// 5.2 adds set_rate. Per the spec's Design Notes, this is a conservative
// default ("some rate to drive at"), documented here as a named constant,
// not a permanent tuning decision -- no AC in this story observably
// depends on its exact value, only that requests begin.
const defaultRate = 1 * time.Second

// requestTimeout bounds each individual POST /orders call, so a hung/slow
// frontend can't stall a future tick -- AD-23's "failures simply fail/
// time out" model, not a reason for the generator itself to ever fail or
// stop.
const requestTimeout = 5 * time.Second

// Generator is the Workload port's implementation: a rate-limited HTTP
// load generator targeting frontend's POST /orders. Constructed once (via
// New) and reused across every start()/stop()/get_status() call --
// mirrors metricsquery.Client's own at-startup, reused-across-requests
// lifetime (cmd/control-plane/main.go's runServeWith).
type Generator struct {
	frontendAddr string
	client       *http.Client

	// rate is set to defaultRate by New. It is a plain field (not
	// protected by mu) rather than a constant only so tests in this
	// package can substitute a much shorter interval before calling
	// Start -- Story 5.2 is what makes it genuinely runtime-adjustable
	// (set_rate); this story never mutates it after construction.
	rate time.Duration

	mu      sync.Mutex
	running bool
	stop    chan struct{}
	// wg tracks the single in-flight run() goroutine (one per Start/Stop
	// pair), so Stop() can wait for it to actually exit before returning
	// -- otherwise a tick already selected just before close(stop) could
	// still spawn one more fireRequest after Stop() has returned.
	wg sync.WaitGroup
}

// New builds a Generator targeting frontendAddr (cmd/control-plane/
// main.go's --frontend-addr flag, defaulting to "http://frontend:8080").
// It validates frontendAddr up front (a malformed value is a startup
// configuration error, not a per-request one) -- mirroring
// metricsquery.NewClient's own fail-fast validation of --prometheus-addr,
// so runServeWith can reject it the same way, before Serve ever starts,
// rather than only discovering it at the first tick.
//
// Its http.Client sets AD-3's connection-recycling settings -- a low
// MaxIdleConnsPerHost and short IdleConnTimeout, so Kubernetes' per-
// connection ClusterIP load balancing picks up pods added/removed by a
// scale() call within a few seconds -- mirroring cmd/frontend/main.go's
// own newDownstreamClient exactly. Never http.DefaultClient unmodified
// (AD-3).
func New(frontendAddr string) (*Generator, error) {
	trimmed := strings.TrimSuffix(frontendAddr, "/")
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("workloadgen: invalid frontend address %q: %w", frontendAddr, err)
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("workloadgen: invalid frontend address %q: must be an absolute URL with scheme and host", frontendAddr)
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 2
	transport.IdleConnTimeout = 5 * time.Second

	return &Generator{
		frontendAddr: trimmed,
		client:       &http.Client{Transport: transport, Timeout: requestTimeout},
		rate:         defaultRate,
	}, nil
}

// Start begins issuing POST /orders requests to frontend at g.rate,
// transitioning to StateRunning. Idempotent per the spec's Always
// section: calling Start while already running spins up no second
// request loop, and returns without error (Start itself has no return
// value -- there is nothing that can fail here, per AD-23: it performs no
// precondition check against frontend's own reachability/deployment
// state before beginning).
func (g *Generator) Start() {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.running {
		return
	}
	g.running = true
	stop := make(chan struct{})
	g.stop = stop
	g.wg.Add(1)
	go g.run(stop)
}

// Stop ceases request generation, transitioning to StateStopped. It waits
// for run()'s goroutine to actually exit before returning, so "no more
// requests after Stop() returns" is a real guarantee rather than a race
// against a tick that was already selected just before the stop channel
// closed. Idempotent per the spec's Always section: calling Stop while
// already stopped is a no-op (and, since wg was never incremented for
// that non-existent loop, never waits) -- never an error.
func (g *Generator) Stop() {
	g.mu.Lock()
	if !g.running {
		g.mu.Unlock()
		return
	}
	g.running = false
	close(g.stop)
	g.stop = nil
	g.mu.Unlock()

	g.wg.Wait()
}

// State reports the generator's own real running/stopped state --
// exactly the current value of the running flag Start/Stop maintain,
// never a derived label, and independent of whether frontend itself
// exists or is reachable (AD-23).
func (g *Generator) State() State {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.running {
		return StateRunning
	}
	return StateStopped
}

// run is the request-tick loop started by Start, one per Start/Stop
// pair. It ticks at g.rate and fires each request in its own goroutine
// (the spec's Design Notes: "one request per tick, fired without
// blocking the ticker"), so a slow/hung frontend response can't stall the
// next tick -- matching AD-23's "failures simply fail/time out" model
// rather than accidentally serializing the generator's own rate on
// downstream latency.
func (g *Generator) run(stop <-chan struct{}) {
	defer g.wg.Done()

	ticker := time.NewTicker(g.rate)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			go g.fireRequest()
		}
	}
}

// fireRequest issues one POST /orders request to frontend, bounded by
// requestTimeout via g.client's own Timeout (set in New) -- no separate
// per-request context deadline, matching cmd/frontend/main.go's own
// downstream client, which relies on http.Client.Timeout alone. Any
// failure (connection refused, timeout, non-2xx response) is dropped
// silently, never retried and never surfaced as a Workload-level error --
// per the spec's Always section, it only shows up as zero/low offered
// rate via Metrics (Epic 4).
func (g *Generator) fireRequest() {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, g.frontendAddr+"/orders", nil)
	if err != nil {
		// Only reachable if frontendAddr itself is malformed -- a startup
		// configuration mistake, not a per-request failure -- so this is
		// logged (unlike a genuine request failure below), but still
		// never surfaced as a Workload-level error/returned value: Start
		// has nothing to return it through.
		log.Printf("workloadgen: build request: %v", err)
		return
	}

	resp, err := g.client.Do(req)
	if err != nil {
		// Dropped silently per AD-23/the spec's Always section: not even
		// logged, so a genuinely down/unreachable frontend doesn't spam
		// this process's logs forever at g.rate.
		return
	}
	defer resp.Body.Close()
	// Drain the body so the underlying connection is eligible for reuse
	// (AD-3's connection recycling only helps if idle connections are
	// actually returned to the pool) -- the response content itself is
	// never inspected; a non-2xx status is exactly as "dropped silently"
	// as a transport-level failure above.
	_, _ = io.Copy(io.Discard, resp.Body)
}
