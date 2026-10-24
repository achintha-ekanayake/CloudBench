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
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"cloudbench/internal/controlplane/k8sclient"
	"cloudbench/internal/httpclient"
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

// defaultRate is New's own initial per-request interval, in effect until the
// first SetRate call. Start() does not reset g.interval back to this
// value on a later Stop()/Start() cycle (epic-5-retro-2026-09-18.md
// Finding B) -- a configured rate persists across restarts, matching any
// other piece of operator-configured state. Documented here as a named
// constant, not a permanent tuning decision -- no AC observably depends
// on its exact value, only that requests begin.
const defaultRate = 1 * time.Second

// requestTimeout bounds each individual POST /orders call, so a hung/slow
// frontend can't stall the pacing loop's next wake-up -- AD-23's "failures simply fail/
// time out" model, not a reason for the generator itself to ever fail or
// stop.
const requestTimeout = 5 * time.Second

// maxInFlightRequests bounds the number of fireRequest goroutines run()
// will have outstanding at once (this story: epic-5-retro-2026-09-18.md
// Finding E / spec-load-profile-driver SPEC.md CAP-2). Without a bound, an
// extreme configured rate against a slow/unresponsive target grows
// concurrent in-flight requests without limit, risking the control-plane
// process's own resource exhaustion -- run() spawns "go g.fireRequest()"
// for every request that falls due, with nothing else to stop that growth. A package-level var, not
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
// leave the semaphore permanently empty of capacity (every send's
// non-blocking acquire fails, silently dropping every request forever
// with no diagnostic) and a negative value panics make() outright. Both
// are clamped to 1, so a misconfigured override degrades to serialized
// single-flight firing instead of either failure mode.
//
// Called exactly once per Generator, by New, which stores the result in
// Generator.inFlightCap -- see that field for why it must not be read a
// second time.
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
	// inFlightCap is inFlightCapacity() read exactly once, in New, and is
	// the only value that sizes both the client's per-host idle pool and
	// each generation's in-flight semaphore (epic-7 retro A25/A43).
	// maxInFlightRequests is a package var so tests can override it, so
	// reading it twice let the pool and the bound be sized from two
	// different values: a test (or a future flag) that changed it between
	// New and Start would leave a semaphore larger than the pool, which
	// dials per request -- the AD-3 collapse this client exists to avoid.
	// Written once before the Generator is shared, never mutated, so it
	// needs no mu.
	inFlightCap int

	mu sync.Mutex
	// interval is set to defaultRate by New, and from then on is the
	// single source of truth for run()'s pacing: the per-request period the
	// clock-based pacer computes due requests from. It lives under mu
	// (Story 5.2, unlike the Story 5.1 field it replaces): SetRate
	// mutates it while running, and run()'s loop polls it on every
	// wake-up to notice a change, restart its epoch, and Reset its ticker
	// accordingly -- tests in this package still substitute a much shorter
	// value directly (a white-box field write, same package) before calling
	// Start.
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
	// before returning -- otherwise a wake-up already selected just before
	// close(stop) could still send a batch of requests after Stop() has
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
	// story, CAP-3): firedCount counts requests that actually acquired an
	// inFlight slot and fired -- a send CAP-2's bound drops never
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
// rather than only discovering it at the first request.
//
// Its http.Client is internal/httpclient's shared AD-3 client: connections
// are pooled (MaxIdleConnsPerHost = maxInFlightRequests, since that is the
// most requests this generator ever has in flight against its one target
// host, so steady load reuses connections instead of dialing per request --
// a pool of 2 exhausted the ephemeral-port range within ~20s at 3000 req/s),
// but each is retired once it is old (httpclient.DefaultConnLifetime), so Kubernetes' per-connection
// ClusterIP load balancing still picks up pods added/removed by a scale()
// call within a few seconds (SPEC.md CAP-8). Never http.DefaultClient
// unmodified (AD-3).
func New(frontendAddr string) (*Generator, error) {
	// TrimRight, not TrimSuffix (epic-7 retro A13): TrimSuffix strips one
	// trailing slash, so "http://frontend:8080//" kept a stray "/" that
	// doubled up in every request URL built from it. cmd/profile-runner
	// found and fixed this in its own copy of the same six lines and left
	// this one as it was; the two now agree.
	trimmed := strings.TrimRight(frontendAddr, "/")
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("workloadgen: invalid frontend address %q: %w", frontendAddr, err)
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("workloadgen: invalid frontend address %q: must be an absolute URL with scheme and host", frontendAddr)
	}

	inFlightCap := inFlightCapacity()
	client := httpclient.New(httpclient.Config{
		ConnLifetime:        httpclient.DefaultConnLifetime,
		IdleConnTimeout:     httpclient.DefaultIdleConnTimeout,
		MaxIdleConnsPerHost: inFlightCap,
		Timeout:             requestTimeout,
	})

	return &Generator{
		frontendAddr: trimmed,
		client:       client,
		inFlightCap:  inFlightCap,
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
	inFlight := make(chan struct{}, g.inFlightCap)
	go g.run(stop, wg, inFlight)
}

// Stop ceases request generation, transitioning to StateStopped. It waits
// for the current generation's run() goroutine to actually exit before
// returning, so "no new requests are sent after Stop() returns" is a
// real guarantee rather than a race against a wake-up that was already
// selected just before the stop channel closed. That guarantee covers
// sending, not in-flight requests already spawned by the immediately
// preceding wake-up (which can be a batch of up to the in-flight capacity):
// fireRequest runs in its own untracked goroutine (see run's own doc
// comment), so those may still complete shortly after Stop() returns -- expected and accepted, not a bug (epic-5-retro-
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

// SetRate re-targets the running generator's per-request interval so its offered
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
// g.interval, on its next wake-up -- a bounded propagation delay of at most
// one wake period (100ms at the outside, see maxWakePeriod). Polling, not a
// signal channel (Story 5.2's Design Notes), to avoid a Stop()/SetRate()
// send race on an unbuffered channel deadlocking or leaking the run()
// goroutine.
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
	// rate that is actually in effect now, not blend in sends fired under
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
// comments) -- the count of requests that actually acquired an inFlight slot
// and fired, divided by the window's elapsed duration. A send the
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
// Start()/SetRate() -- before more than a wake-up or two has had a chance
// to fire -- divides by a very small elapsed denominator and can read
// noisy, even transiently *above* TargetRate(): the first wake-up fires
// everything that fell due since the window opened as one batch, and a
// catch-up batch after a stall can overshoot by more than a single
// request. This is an inherent property of any windowed rate measured over
// a short elapsed time, not a defect; it settles toward a representative
// value as the window accumulates more wake-ups. Reads meant to detect
// real, sustained saturation should allow the window a reasonable number
// of wake-ups to elapse first, the same way this package's own saturation test does.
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
// per-request period the pacer works from: interval = 1s / rate. Only ever
// called with ratePerSecond > 0 -- SetRate validates that before calling
// this. That alone doesn't bound the *result*, though: per AD-23, SetRate
// accepts any rate > 0 with no upper or lower bound, so the float64 division
// can still leave time.Duration's range. A very large rate truncates below
// 1ns to 0 (left as 0: run() clamps it via tickerSafeInterval, and the
// resulting 1ns period simply means "as fast as the in-flight bound
// allows"). A very small rate makes 1s/rate exceed the int64 range, where
// the float64->int64 conversion is implementation-defined and in practice
// wraps negative -- which the clock-based pacer would then read as "fire
// constantly", the opposite of what a near-zero rate means. That case
// saturates to the maximum time.Duration instead, so a rate this low
// effectively never fires.
func rateToInterval(ratePerSecond float64) time.Duration {
	nanos := float64(time.Second) / ratePerSecond
	// float64(math.MaxInt64) rounds up to exactly 2^63, so >= (not >) is
	// required. The negated < also saturates a NaN quotient rather than
	// converting it.
	if !(nanos < float64(math.MaxInt64)) {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(nanos)
}

// minTickerInterval is the floor run() enforces on any per-request interval
// it works from -- a non-positive interval would otherwise divide by zero
// when the pacer computes how many requests are due, and it is also the
// safe input for the ticker calls. 1ns is small enough to never be the
// effective rate limiter in practice (the in-flight bound and the wake
// period dominate), it just guarantees the pacer never sees a non-positive
// value.
const minTickerInterval = 1 * time.Nanosecond

// tickerSafeInterval clamps interval to minTickerInterval when it isn't a
// usable positive duration -- covers rateToInterval's own doc-commented
// extreme (truncation to 0) without ever rejecting or capping the *rate*
// SetRate itself accepts (AD-23's no upper bound requirement stays intact;
// this only guards the pacer's arithmetic).
func tickerSafeInterval(interval time.Duration) time.Duration {
	if interval <= 0 {
		return minTickerInterval
	}
	return interval
}

const (
	// minWakePeriod is the shortest period run() wakes at. A Go ticker
	// delivers roughly 1000 ticks/s regardless of the interval asked for, so
	// asking for less only burns CPU; a rate that needs more than one request
	// per millisecond is served by firing a batch per wake-up instead.
	minWakePeriod = 1 * time.Millisecond
	// maxWakePeriod caps the wake period so a SetRate arriving while the
	// per-request interval is very long (e.g. 0.0001/s = 10000s) is noticed
	// within 100ms instead of after that interval.
	maxWakePeriod = 100 * time.Millisecond
)

// wakePeriod is how often run() wakes to compute and fire whatever is due:
// the per-request interval clamped to [minWakePeriod, maxWakePeriod]. It is
// deliberately not min(interval, minWakePeriod), which would busy-loop at
// extreme rates.
func wakePeriod(interval time.Duration) time.Duration {
	if interval < minWakePeriod {
		return minWakePeriod
	}
	if interval > maxWakePeriod {
		return maxWakePeriod
	}
	return interval
}

// run is the pacing loop started by Start, one per Start/Stop pair. It is a
// clock-based pacer: the time.Ticker is only a wake-up signal, not the source of "one request per
// tick". A Go ticker delivers about 1000 ticks/s no matter what interval it
// is given, so firing one request per tick capped the generator near 1000
// req/s. Instead, on each wake-up run() computes from the clock how many
// requests are due -- elapsed/interval minus the number already issued since
// the current epoch -- and fires them as one batch, each in its own
// goroutine (the spec's Design Notes: "fired without blocking the ticker"),
// so a slow/hung frontend response can't stall the next wake-up -- matching
// AD-23's "failures simply fail/time out" model rather than accidentally
// serializing the generator's own rate on downstream latency. The pacing
// state (epoch, issued) is local to this function; g.interval stays the
// per-request period and remains the only shared input.
//
// Each wake-up re-reads g.interval under mu first. If SetRate changed it,
// the epoch and issued count reset to "now"/0 and the ticker is Reset to the
// new wake period, so the new rate is paced against its own clock rather
// than the old epoch (polling, not a signal channel; see SetRate's own doc
// comment for why). A wake-up already in progress when SetRate lands may
// still fire one batch under the old rate; that batch is bounded and the
// achieved-rate window already resets in SetRate.
//
// Each send is gated behind inFlight, a fixed-capacity semaphore for this
// run() generation alone: a non-blocking acquire via select/default,
// so a saturated semaphore drops the send rather than queueing or blocking
// (open loop: the bound may drop a send, never delay one). A wake-up
// attempts at most cap(inFlight) sends and stops at the first failed
// acquire; every request that was due counts as issued whether it fired or
// was dropped, so there is never a backlog -- after a stall (a long GC
// pause, say) exactly one bounded catch-up batch is fired and the rest of
// what was due is dropped. fireRequest itself is never touched. inFlight is
// passed in by Start (never read from a Generator field) so this
// generation's acquire/release calls can never observe a slot left occupied
// by a previous generation -- see Start's own doc comment on the inFlight
// local it constructs.
func (g *Generator) run(stop <-chan struct{}, wg *sync.WaitGroup, inFlight chan struct{}) {
	defer wg.Done()

	g.mu.Lock()
	interval := tickerSafeInterval(g.interval)
	g.mu.Unlock()

	// epoch is taken before the ticker exists, so the ticker's first
	// wake-up is never earlier than epoch+wakePeriod and the count of due
	// requests at any wake-up is never short by a sliver of clock skew.
	epoch := time.Now()
	var issued int64

	ticker := time.NewTicker(wakePeriod(interval))
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			// Read the current interval before computing what is due, so a
			// SetRate is never paced against the old epoch.
			g.mu.Lock()
			current := tickerSafeInterval(g.interval)
			g.mu.Unlock()

			now := time.Now()
			if current != interval {
				interval = current
				epoch = now
				issued = 0
				ticker.Reset(wakePeriod(interval))
			}

			due := int64(now.Sub(epoch)/interval) - issued
			if due <= 0 {
				continue
			}
			attempts := due
			if capacity := int64(cap(inFlight)); attempts > capacity {
				attempts = capacity
			}
			// A Stop() that closed stop while this wake-up was already
			// selected must not still send a batch: select picks
			// randomly between ready cases.
			select {
			case <-stop:
				return
			default:
			}
			fired := g.fireBatch(inFlight, attempts)
			// Everything that was due is issued -- fired or dropped. Not
			// carrying the dropped remainder forward is what keeps the
			// pacer open-loop with no backlog.
			issued += due

			// firedCount grows once per wake-up, by the number fired, in
			// its own short critical section, and only while g.running:
			// a wake-up already selected via ticker.C just before Stop()
			// closed g.stop runs to completion regardless of a concurrent
			// Stop(), and without the g.running check it could increment
			// firedCount *after* Stop() had frozen windowEnd, counting
			// sends the frozen denominator never measured.
			// Checking g.running in the same critical section
			// Stop() sets it false in guarantees firedCount only grows
			// while the window Stop() will freeze is still open. The
			// requests themselves still fire either way -- only the
			// accounting is skipped.
			g.addFired(stop, fired)
		}
	}
}

// addFired adds n to firedCount, but only while the generator generation
// identified by stop (the channel run() was started with) is still the
// running one -- see the comment in run() for why the check must be made in
// the same critical section Stop() clears g.running in. Checking g.running
// alone is not enough: Stop() releases mu before waiting for run() to exit,
// so a Start() can begin a new generation while the old run() is still
// finishing a batch, and that batch would otherwise be credited to the new
// generation's window. Each generation has its own stop channel, so
// comparing it against g.stop tells them apart.
func (g *Generator) addFired(stop <-chan struct{}, n int64) {
	if n <= 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running && g.stop == stop {
		g.firedCount += n
	}
}

// fireBatch makes up to attempts non-blocking attempts to acquire an
// inFlight slot and fire a request in its own goroutine, stopping at the
// first attempt that finds the semaphore full (a slot cannot free up in the
// middle of a batch in any way that would change what a caller sees, and
// continuing would only spin). It returns how many requests were actually
// fired. A full semaphore drops the remaining sends -- never queues or
// delays them.
func (g *Generator) fireBatch(inFlight chan struct{}, attempts int64) int64 {
	var fired int64
	for i := int64(0); i < attempts; i++ {
		select {
		case inFlight <- struct{}{}:
			fired++
			go func() {
				defer func() { <-inFlight }()
				g.fireRequest()
			}()
		default:
			return fired
		}
	}
	return fired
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
		// this process's logs forever at the configured request rate.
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
