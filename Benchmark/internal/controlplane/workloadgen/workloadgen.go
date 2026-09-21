// Package workloadgen implements the Workload port's start()/stop()/
// get_status()/set_rate() operations (AD-2, Stories 5.1-5.2): a rate-
// limited HTTP load generator that issues POST requests against
// frontend's /orders endpoint (AD-2's Workload-to-frontend binding -- the
// target is always literally "frontend", never parameterized by
// service_id per the spec's Never section).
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

	"cloudbench/internal/controlplane/k8sclient"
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

// defaultRate is New's own initial tick interval, in effect until the
// first SetRate call. Start() does not reset g.interval back to this
// value on a later Stop()/Start() cycle (epic-5-retro-2026-09-18.md
// Finding B) -- a configured rate persists across restarts, matching any
// other piece of operator-configured state. Documented here as a named
// constant, not a permanent tuning decision -- no AC observably depends
// on its exact value, only that requests begin.
const defaultRate = 1 * time.Second

// requestTimeout bounds each individual POST /orders call, so a hung/slow
// frontend can't stall a future tick -- AD-23's "failures simply fail/
// time out" model, not a reason for the generator itself to ever fail or
// stop.
const requestTimeout = 5 * time.Second

// maxInFlightRequests bounds the number of fireRequest goroutines run()
// will have outstanding at once (this story: epic-5-retro-2026-09-18.md
// Finding E / spec-load-profile-driver SPEC.md CAP-2). Without a bound, an
// extreme configured rate against a slow/unresponsive target grows
// concurrent in-flight requests without limit, risking the control-plane
// process's own resource exhaustion -- run() spawns "go g.fireRequest()"
// per tick with nothing else to stop that growth. A package-level var, not
// a const, purely so this package's own tests can override it to a small
// value before calling Start (mirrors faultinject's own faultDaemonPort
// test-only override convention) -- production code never changes it.
// Sized at 1000: no live cluster is available in this environment to
// load-test a production value, so this is a generous, documented default
// -- at requestTimeout=5s worst-case hold per request, 1000 goroutines is
// a small, fixed resource ceiling, well above any realistic demo-scale
// rate against a healthy target, retunable later without any interface
// change.
var maxInFlightRequests = 1000

// inFlightCapacity guards maxInFlightRequests before it sizes a semaphore
// channel: <=0 is never a usable buffered-channel capacity -- 0 would
// leave the semaphore permanently empty of capacity (every tick's
// non-blocking acquire fails, silently dropping every request forever
// with no diagnostic) and a negative value panics make() outright. Both
// are clamped to 1, so a misconfigured override degrades to serialized
// single-flight firing instead of either failure mode.
func inFlightCapacity() int {
	if maxInFlightRequests <= 0 {
		return 1
	}
	return maxInFlightRequests
}

// Generator is the Workload port's implementation: a rate-limited HTTP
// load generator targeting frontend's POST /orders. Constructed once (via
// New) and reused across every start()/stop()/get_status()/set_rate() call --
// mirrors metricsquery.Client's own at-startup, reused-across-requests
// lifetime (cmd/control-plane/main.go's runServeWith).
type Generator struct {
	frontendAddr string
	client       *http.Client

	mu sync.Mutex
	// interval is set to defaultRate by New, and from then on is the
	// single source of truth for run()'s tick rate. It lives under mu
	// (Story 5.2, unlike the Story 5.1 field it replaces): SetRate
	// mutates it while running, and run()'s loop polls it after every
	// tick to notice a change and Reset its ticker accordingly -- tests
	// in this package still substitute a much shorter value directly
	// (a white-box field write, same package) before calling Start.
	interval time.Duration
	// targetRate is the raw rate (requests/second) SetRate() was last
	// called with (or defaultRate's own equivalent rate before the first
	// call), stored alongside interval rather than derived back from it
	// (review finding, this story): rateToInterval's own doc comment
	// already documents that an extreme rate truncates interval to 0 or
	// overflows it negative, and deriving TargetRate() from interval would
	// then collapse a legitimately-configured extreme rate to a reported
	// 0 -- indistinguishable from "nothing configured yet" and directly
	// contradicting AD-23's own no-upper-bound guarantee. Storing the
	// original value sidesteps that lossy round-trip entirely.
	targetRate float64
	running    bool
	stop       chan struct{}
	// wg tracks the single in-flight run() goroutine for the *current*
	// Start/Stop generation, so Stop() can wait for it to actually exit
	// before returning -- otherwise a tick already selected just before
	// close(stop) could still spawn one more fireRequest after Stop() has
	// returned. It is a fresh *sync.WaitGroup per generation (allocated in
	// Start, captured locally by Stop before Stop releases mu), not one
	// long-lived WaitGroup reused across every Start/Stop cycle
	// (epic-5-retro-2026-09-18.md Finding A): reusing a single WaitGroup
	// across generations lets a concurrent Start() call Add(1) on it while
	// a previous Stop()'s Wait() is still draining -- empirically
	// confirmed to panic with "sync: WaitGroup is reused before previous
	// Wait has returned" under rapid concurrent Start/Stop cycling. A
	// fresh WaitGroup per generation makes that reuse structurally
	// impossible: Add and a given Wait call are never on the same object
	// across two different generations.
	wg *sync.WaitGroup
	// firedCount, windowStart, and windowEnd back AchievedRate() (this
	// story, CAP-3): firedCount counts ticks that actually acquired an
	// inFlight slot and fired -- a tick CAP-2's bound drops never
	// increments it. windowStart resets to time.Now() (and firedCount to
	// 0) on every Start() and every successful SetRate(), so
	// AchievedRate() always measures "since the currently configured rate
	// took effect," never a blended average across earlier, different
	// rates -- see AchievedRate's own doc comment for why that matters.
	// windowEnd is the zero value while running (AchievedRate uses
	// time.Now() as the window's end); Stop() sets it once, freezing the
	// window there, so a caller reading AchievedRate() long after a stop
	// sees the run's actual last measurement, not a rate that keeps
	// decaying toward zero as wall-clock time passes with nothing new
	// fired.
	firedCount  int64
	windowStart time.Time
	windowEnd   time.Time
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
		interval:     defaultRate,
		targetRate:   1 / defaultRate.Seconds(),
	}, nil
}

// Start begins issuing POST /orders requests to frontend at g.interval,
// transitioning to StateRunning. Idempotent per the spec's Always
// section: calling Start while already running spins up no second
// request loop, and returns without error (Start itself has no return
// value -- there is nothing that can fail here, per AD-23: it performs no
// precondition check against frontend's own reachability/deployment
// state before beginning).
//
// Start deliberately does NOT reset g.interval (epic-5-retro-2026-09-18.md
// Finding B): a prior SetRate call's value survives a Stop()/Start()
// cycle on the same Generator, the same way any other piece of operator-
// configured state would. This is the decided behavior, not an oversight
// -- an operator stopping one run and starting a fresh one most likely
// wants to resume at the rate they last configured, not silently fall
// back to defaultRate. New's own construction is the only place
// g.interval is ever set to defaultRate; a caller wanting a true reset
// calls SetRate explicitly after Start.
func (g *Generator) Start() {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.running {
		return
	}
	g.running = true
	stop := make(chan struct{})
	g.stop = stop
	wg := &sync.WaitGroup{}
	wg.Add(1)
	g.wg = wg
	// Fresh achieved-rate measurement window for this generation (this
	// story) -- see the struct field comments for why both Start() and
	// SetRate() reset it, and why windowEnd is cleared back to the zero
	// value here (a stale windowEnd left over from a previous Stop() must
	// never freeze this new generation's own window).
	g.firedCount = 0
	g.windowStart = time.Now()
	g.windowEnd = time.Time{}
	// inFlight is allocated fresh per generation, exactly like wg above
	// (never a single long-lived channel reused across Start/Stop cycles):
	// Stop() only waits for run() itself to exit, never for outstanding
	// fireRequest goroutines to release their semaphore slot first (see
	// Stop's own doc comment), so a slow/hung target's in-flight requests
	// from a prior generation can still be holding slots for up to
	// requestTimeout after Stop() returns. Reusing a single g.inFlight
	// channel across generations would let a fresh Start() inherit a
	// partially (or fully) occupied semaphore from the just-stopped
	// generation. A fresh channel per generation, passed into run() as a
	// parameter rather than read from a field, makes that impossible: each
	// generation's acquire/release calls only ever reference their own
	// generation's channel.
	inFlight := make(chan struct{}, inFlightCapacity())
	go g.run(stop, wg, inFlight)
}

// Stop ceases request generation, transitioning to StateStopped. It waits
// for the current generation's run() goroutine to actually exit before
// returning, so "no more new request ticks after Stop() returns" is a
// real guarantee rather than a race against a tick that was already
// selected just before the stop channel closed. That guarantee covers
// ticks, not in-flight requests already spawned by the immediately
// preceding tick: fireRequest runs in its own untracked goroutine (see
// run's own doc comment), so one may still complete shortly after Stop()
// returns -- expected and accepted, not a bug (epic-5-retro-
// 2026-09-18.md Finding H). Idempotent per the spec's Always section:
// calling Stop while already stopped is a no-op (and, since no wg exists
// for that non-existent loop, never waits) -- never an error.
func (g *Generator) Stop() {
	g.mu.Lock()
	if !g.running {
		g.mu.Unlock()
		return
	}
	g.running = false
	close(g.stop)
	g.stop = nil
	wg := g.wg
	g.wg = nil
	// Freezes the achieved-rate window's end at the moment of stopping
	// (this story) -- see the struct field comment on windowEnd for why
	// AchievedRate() must not keep measuring elapsed time against a
	// generator that has already stopped firing.
	g.windowEnd = time.Now()
	g.mu.Unlock()

	wg.Wait()
}

// State reports the generator's own real running/stopped state --
// exactly the current value of the running flag Start/Stop maintain,
// never a derived label, and independent of whether frontend itself
// exists or is reachable (AD-23).
func (g *Generator) State() State {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stateLocked()
}

// stateLocked is State()'s own body, factored out so Status() below can
// read state and both rates as one atomic snapshot under a single
// mu.Lock() -- sync.Mutex isn't reentrant, so State() itself can't be
// called while already holding mu.
func (g *Generator) stateLocked() State {
	if g.running {
		return StateRunning
	}
	return StateStopped
}

// SetRate re-targets the running generator's tick interval so its offered
// request rate converges toward ratePerSecond (Story 5.2, AD-23). A
// ratePerSecond <= 0 is rejected regardless of the generator's current
// state -- stop() is the correct call for zero, not SetRate(0) -- and this
// check runs before the running check below so a malformed request 400s
// identically whether or not the generator happens to be running right
// now (this story's Design Notes). Called while stopped is rejected too:
// set_rate never silently queues a rate change or auto-starts the
// generator. No upper bound is enforced (AD-23) -- a rate that exceeds
// frontend's real capacity is intentionally accepted as-is.
//
// The new interval takes effect the next time run()'s loop polls
// g.interval, after its current tick fires -- a bounded, up-to-one-tick
// propagation delay (this story's Design Notes: polling instead of a
// signal channel, to avoid a Stop()/SetRate() send race on an unbuffered
// channel deadlocking or leaking the run() goroutine).
func (g *Generator) SetRate(ratePerSecond float64) error {
	if ratePerSecond <= 0 {
		return k8sclient.NewInvalidRateError(ratePerSecond)
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.running {
		return k8sclient.NewWorkloadNotRunningError()
	}

	g.interval = rateToInterval(ratePerSecond)
	g.targetRate = ratePerSecond
	// A successful rate change starts a fresh achieved-rate measurement
	// window too (this story) -- AchievedRate() must measure against the
	// rate that is actually in effect now, not blend in ticks fired under
	// whatever rate was configured before this call.
	g.firedCount = 0
	g.windowStart = time.Now()
	return nil
}

// TargetRate reports the generator's currently configured target rate
// (requests/second) -- the inverse of g.interval, the same value the last
// successful SetRate() call was given (or defaultRate's own equivalent
// rate if SetRate has never been called). Reads correctly whether running
// or stopped -- it reports what rate is configured, independent of
// whether the generator is currently acting on it. Complements
// AchievedRate: a caller compares the two to tell target-service-slowness
// apart from the generator itself being the bottleneck (CAP-3).
func (g *Generator) TargetRate() float64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.targetRate
}

// AchievedRate reports the generator's actually-achieved request rate, in
// requests/second, since its measurement window last reset (Start() or
// the most recent successful SetRate() call, per the struct field
// comments) -- the count of ticks that actually acquired an inFlight slot
// and fired, divided by the window's elapsed duration. A tick CAP-2's
// concurrency bound dropped never counts as achieved, which is exactly
// what makes this useful: AchievedRate() measurably below TargetRate()
// means the generator's own capacity, not the target service, is limiting
// the offered load -- distinct from Metrics reporting low served
// throughput while AchievedRate() ≈ TargetRate(), which instead means the
// target itself is slow or failing (CAP-3, spec-load-profile-driver
// SPEC.md). The window's end is time.Now() while running, or the frozen
// windowEnd Stop() recorded once stopped -- so a stopped generator
// reports its last real measurement, not a rate that keeps decaying
// toward zero as wall-clock time passes with nothing new fired. Returns 0
// before any window has had a chance to elapse.
//
// Caveat (review finding, this story): a read taken very soon after
// Start()/SetRate() -- before more than a tick or two has had a chance to
// fire -- divides by a very small elapsed denominator and can read noisy,
// even transiently *above* TargetRate() on a single early tick. This is
// an inherent property of any windowed rate measured over a short elapsed
// time, not a defect; it settles toward a representative value as the
// window accumulates more ticks. Reads meant to detect real, sustained
// CAP-2 saturation should allow the window a reasonable number of ticks
// to elapse first, the same way this package's own saturation test does.
func (g *Generator) AchievedRate() float64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.achievedRateLocked()
}

// achievedRateLocked is AchievedRate()'s own body, factored out for the
// same reentrancy reason as stateLocked above.
func (g *Generator) achievedRateLocked() float64 {
	end := time.Now()
	if !g.running {
		end = g.windowEnd
	}
	elapsed := end.Sub(g.windowStart).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return float64(g.firedCount) / elapsed
}

// Status reports State(), TargetRate(), and AchievedRate() together as
// one atomic snapshot under a single mu.Lock() (review finding, this
// story): calling the three methods separately can interleave with a
// concurrent SetRate()/Stop() between calls, producing a combination that
// was never a real, coherent state at any single instant (e.g. a
// just-stopped state paired with an achieved rate from a window a
// concurrent SetRate() had already reset). GET /api/workload/status uses
// this instead of the three individual methods for exactly that reason.
func (g *Generator) Status() (state State, targetRate, achievedRate float64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stateLocked(), g.targetRate, g.achievedRateLocked()
}

// rateToInterval converts a requested requests-per-second rate into the
// tick interval run()'s ticker fires at: interval = 1s / rate. Only ever
// called with ratePerSecond > 0 -- SetRate validates that before calling
// this. That alone doesn't bound the *result*, though: per AD-23/this
// story's Always section, SetRate accepts any rate > 0 with no upper
// bound, so the float64 division here can still produce a duration
// time.NewTicker/ticker.Reset would reject -- a very large rate truncates
// below 1ns to 0, and a very small one can overflow time.Duration's int64
// range during the float64->int64 conversion (implementation-defined per
// the Go spec, not guaranteed positive). See minTickerInterval below,
// which run() applies at its two points of use instead of capping the
// rate this function accepts.
func rateToInterval(ratePerSecond float64) time.Duration {
	return time.Duration(float64(time.Second) / ratePerSecond)
}

// minTickerInterval is the floor run() enforces on any interval it is
// about to hand to time.NewTicker or ticker.Reset -- both panic on a
// non-positive duration, and run() runs in a bare goroutine with no
// recover(), so an unguarded call would crash the whole control-plane
// process (externally reachable via a single POST /api/workload/rate).
// 1ns is small enough to never be the effective rate limiter in practice
// (fireRequest's own network round-trip dominates), it just guarantees
// the ticker call itself never sees a non-positive value.
const minTickerInterval = 1 * time.Nanosecond

// tickerSafeInterval clamps interval to minTickerInterval when it isn't a
// usable positive duration -- covers rateToInterval's own doc-commented
// extremes (truncation to 0, or an implementation-defined/overflowed
// result from an out-of-range float64->int64 conversion) without ever
// rejecting or capping the *rate* SetRate itself accepts (AD-23's no
// upper bound requirement stays intact; this only guards the ticker
// call).
func tickerSafeInterval(interval time.Duration) time.Duration {
	if interval <= 0 {
		return minTickerInterval
	}
	return interval
}

// run is the request-tick loop started by Start, one per Start/Stop
// pair. It ticks at g.interval and fires each request in its own
// goroutine (the spec's Design Notes: "one request per tick, fired
// without blocking the ticker"), so a slow/hung frontend response can't
// stall the next tick -- matching AD-23's "failures simply fail/time out"
// model rather than accidentally serializing the generator's own rate on
// downstream latency. After each tick fires, it re-reads g.interval under
// mu and calls ticker.Reset if SetRate changed it in the meantime (Story
// 5.2) -- polling, not a signal channel; see SetRate's own doc comment for
// why.
//
// Each tick's fireRequest call is gated behind inFlight, a fixed-capacity
// semaphore for this run() generation alone (this story): a non-blocking
// acquire via select/default, so a saturated semaphore silently drops that
// tick's request rather than queueing or blocking -- queueing would
// distort a tick's own timing semantics, and blocking here would delay
// this same select loop from observing <-stop, weakening Stop()'s "no more
// new ticks after Stop() returns" guarantee. This matches fireRequest's
// own already-documented "dropped, not retried" failure model exactly.
// fireRequest itself is never touched -- only run()'s own call site
// changes. inFlight is passed in by Start (never read from a Generator
// field) so this generation's acquire/release calls can never observe a
// slot left occupied by a previous generation -- see Start's own doc
// comment on the inFlight local it constructs.
func (g *Generator) run(stop <-chan struct{}, wg *sync.WaitGroup, inFlight chan struct{}) {
	defer wg.Done()

	g.mu.Lock()
	interval := tickerSafeInterval(g.interval)
	g.mu.Unlock()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			fired := false
			select {
			case inFlight <- struct{}{}:
				fired = true
				go func() {
					defer func() { <-inFlight }()
					g.fireRequest()
				}()
			default:
				// Saturated: this tick's request is dropped, not queued or
				// retried (this story's Always/Never sections) -- and does
				// not count toward AchievedRate() (CAP-3's own definition).
			}

			// firedCount's own increment is folded into this same locked
			// section (rather than its own separate Lock/Unlock right
			// above) for two reasons (code-review findings, this story):
			// it halves the per-tick lock overhead back to one
			// acquisition, same as before AchievedRate() existed; and
			// gating it on g.running closes a narrow race where a tick
			// already selected via ticker.C just before Stop() closed
			// g.stop could otherwise still increment firedCount (this
			// select case runs to completion regardless of a concurrent
			// Stop()) *after* Stop() had already frozen windowEnd,
			// silently counting one tick's contribution the frozen
			// denominator never measured. Checking g.running here, in the
			// same critical section Stop() sets it false in, guarantees
			// firedCount only ever grows while the window Stop() will
			// freeze is still genuinely open. The request itself still
			// fires either way -- only the accounting is skipped.
			g.mu.Lock()
			if fired && g.running {
				g.firedCount++
			}
			newInterval := tickerSafeInterval(g.interval)
			g.mu.Unlock()
			if newInterval != interval {
				interval = newInterval
				ticker.Reset(interval)
			}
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
		// this process's logs forever at g.interval's tick rate.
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
