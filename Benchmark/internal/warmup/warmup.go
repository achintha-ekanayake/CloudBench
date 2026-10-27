// Package warmup implements the Reference Benchmark's warm-up dial: an
// off-by-default, Helm-configured slowdown that makes a freshly started
// domain pod serve measurably less than a warm one until its configured
// ramps elapse (SPEC-autoscaler-readiness CAP-2, AD-24, AD-25).
//
// It lives beside internal/{metricsmw,httpserver,httpclient} rather than
// under internal/controlplane/ for the same reason those three do (AD-1):
// the dialled data-plane binaries (cmd/frontend, cmd/catalog,
// cmd/checkout) import it, and a data-plane binary must not reach into
// control-plane code. The package carries no control logic of its own --
// it changes how long a request takes and how much CPU it costs, never
// what a metric means (AD-4) and never a status code.
//
// Shape of the thing, since the pieces only make sense together:
//
//   - Each cost knob carries its OWN ramp (AD-25, and the human's
//     decision on Open Question 1): a cold cache and a cold JIT warm on
//     separate clocks, so `cpu` and `requestTime` are interpolated
//     independently rather than derived from one shared capacity factor.
//   - A ramp is a table of points -- never a formula -- on a time axis
//     and/or a request-count axis. Within one ramp the factor is the
//     lower of its two axes, so a pod is only as warm as its
//     less-advanced axis. The time axis is mandatory whenever the request
//     axis is used, because the request axis advances only while traffic
//     arrives and so cannot guarantee convergence on its own.
//   - The per-request CPU cost is mandatory and primary (AD-25). It is
//     the only mechanism that lowers served rate while raising CPU use,
//     so served-rate-per-CPU falls, which is what AD-24's measured
//     judgement and DRAKE AD-9 actually read. A `cpu` table with no
//     point below 1 is a legal no-op that satisfies the letter while
//     leaving served-rate-per-CPU rising, so it is rejected -- here by
//     Validate, and again at render time by templates/_warmup.tpl. What
//     the per-request burn actually delivers is weaker than "a configured
//     number of CPU-seconds": its budget is wall-clock, so under CFS
//     throttling at the container's CPU limit it returns having consumed
//     a fraction of it. See burnCPU for the regime and why it is left
//     that way.
//   - The OPTIONAL startup CPU burn is a different mechanism with a
//     different unit: a one-off cost paid before the pod serves anything,
//     configured in CPU-SECONDS and metered against this process's own
//     consumed CPU time (burnCPUTime), because the chart bounds it by
//     dividing it by the rendered CPU limit and comparing the result
//     against that service's own tighter probe budget (AD-26). It
//     supplies the traffic-independent boot cost -- class loading, JIT,
//     cache priming -- that a per-request knob cannot reproduce, since
//     that knob only charges a pod for requests it actually serves. It
//     BLOCKS: the pod answers nothing, not even a probe, until it is
//     done, which is why its render-time bound is not optional.
//   - The request-time cost is optional and may never be the only knob
//     imposing cost: alone it raises served-rate-per-CPU and would make a
//     cold pod read as warm. A ramp on either knob whose every point is
//     capacity 1 is rejected: cost-free, it still gates the declared
//     `warm` until its own last point.
//   - Readiness is never gated on warm-up, so a dialled pod is Ready from
//     its first instant: the dial's whole life sits inside
//     `ready-warming` and it emits exactly one transition to `warm`
//     (AD-24). That `warm` is a DECLARED marker -- measurement is the
//     sole authority on whether a pod is warm, and CAP-3's report
//     overlays this claim against the measured curve rather than
//     trusting it. The startup delay, each ramp and each table point
//     crossed are sub-detail carried beside the stage, never stages of
//     their own.
//   - With per-knob ramps the declared `warm` is the LATEST of them: the
//     pod declares `warm` only once every configured ramp has reached
//     capacity 1.
//
// Nothing here carries a default or preset ramp. Every value comes from
// Helm configuration; the calibrated presets are Story 7's, after
// measurement.
package warmup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"sigs.k8s.io/yaml"
)

// The single four-stage vocabulary, shared with DRAKE AD-9 and defined by
// meaning only (AD-24). Exported so Story 5's scale-out delay tool reads
// the spellings from here instead of writing its own copy -- one package,
// one spelling, which is the whole point of a shared vocabulary. The dial
// itself only ever emits StageReadyWarming and StageWarm: StagePending
// and StageStarting are read from the Kubernetes API by that tool, which
// no data-plane service may call (AD-1).
const (
	// StagePending is "the pod exists but has not yet been scheduled".
	StagePending = "pending"
	// StageStarting is "scheduled but not yet Ready".
	StageStarting = "starting"
	// StageReadyWarming is "Ready but has not reached its normal serving
	// capacity" -- where a dialled pod spends its entire dialled life.
	StageReadyWarming = "ready-warming"
	// StageWarm is "has reached its normal serving capacity".
	StageWarm = "warm"
)

// SourceDeclared marks a stage line as the dial's own claim rather than a
// measured judgement. AD-24 requires the distinction to be carried in its
// own field, never as a second stage enum, so a report can overlay the
// declared curve on the measured one without the two spellings colliding.
const SourceDeclared = "declared"

// Knob names. These are the YAML keys, the keys of a stage line's
// capacity_factor object, and the prefix of every validation message, so
// one string identifies a knob everywhere an operator might meet it.
const (
	knobCPU         = "cpu"
	knobRequestTime = "requestTime"
)

// ewmaAlpha smooths the EWMA of the inner handler's own duration. 1/8 is
// the smoothing factor of TCP's own SRTT estimator (RFC 6298) -- a
// standard choice, deliberately not a tuning figure invented here: it is
// a property of how the dial measures itself, not of how slow a pod
// should be. Every figure that decides how slow a pod is comes from the
// Helm-configured tables and nowhere else.
const ewmaAlpha = 0.125

// burnSlabIterations is how much arithmetic the CPU burn does between
// clock reads. It bounds overshoot (one slab, a few microseconds) without
// turning the burn into a clock-reading loop.
const burnSlabIterations = 4096

// unknownPod is what the stage lines report when os.Hostname() fails.
// Spelled once rather than written at both use sites, since Story 5's
// parser has to be able to recognise it.
const unknownPod = "unknown"

// burnCtxCheckSlabs is how many slabs pass between context checks. A
// cancelled request should stop paying promptly, but ctx.Err() takes a
// lock on a cancelCtx, so it is not worth doing every slab.
const burnCtxCheckSlabs = 16

// burnCPUReadSlabs is how many slabs pass between reads of this
// process's own consumed CPU time in the startup burn. Larger than
// burnCtxCheckSlabs because getrusage is a syscall: reading it too often
// would make the burn a loop that mostly makes syscalls, and the
// overshoot it buys back is bounded by one read interval.
const burnCPUReadSlabs = 64

// Config is the warm-up dial's on-disk shape: the YAML the Helm chart
// renders into the cloudbench-warmup ConfigMap and mounts into a dialled
// pod at the path its --warmup-config flag names. Tags are json because
// sigs.k8s.io/yaml converts YAML to JSON before unmarshalling, the same
// way cmd/profile-runner's own profile types do.
//
// The zero value is not a valid config and is not meant to be: a dialled
// pod's config file only exists because warmup.enabled was set, so Load
// plus Validate is the only way a Config is ever obtained in production.
type Config struct {
	// Enabled mirrors the Helm value that caused this file to be
	// rendered at all. It must be true in a loaded file: the chart
	// renders a service's key only when its dial is on and only then
	// passes --warmup-config, so `enabled: false` in a mounted file is a
	// contradiction, and accepting it would install a dial that silently
	// does nothing.
	Enabled bool `json:"enabled"`
	// StartupDelay holds every ramp at its first point for this long
	// before the ramps' clock starts. A Go duration string; empty or
	// "0s" means no delay.
	StartupDelay string `json:"startupDelay,omitempty"`
	// StartupBurn is a one-off CPU cost paid before this pod serves
	// anything at all: class loading, JIT and cache priming are
	// traffic-independent boot work, and the per-request knob cannot
	// reproduce them because it only charges a pod for requests it
	// actually serves.
	//
	// **It is given as a Go duration string that denotes CPU-SECONDS,
	// not wall clock.** The unit is documented here because the string
	// looks like wall clock and is not: at the chart's 250m CPU limit a
	// burn of `1s` costs the pod roughly 4s of wall clock, which is
	// exactly the conversion the chart's probe-budget guard divides by
	// (AD-26). A duration string is also what the chart's own
	// `cloudbench.warmup.seconds` already parses, so the two halves
	// share one spelling. Empty or "0s" means no burn.
	StartupBurn string `json:"startupBurn,omitempty"`
	// CPU is the mandatory, primary knob: extra CPU burned per request
	// before the inner handler runs (AD-25).
	CPU *Ramp `json:"cpu,omitempty"`
	// RequestTime is the optional knob for cold-start costs that are
	// waiting rather than working -- a cold cache filling at its own
	// pace, not the JIT's. It carries its own independent ramp and may
	// never be the only knob imposing cost.
	RequestTime *Ramp `json:"requestTime,omitempty"`
}

// Ramp is one knob's table of points. At least one axis must be
// populated; where both are, the knob's factor is the lower of the two.
type Ramp struct {
	// RampByTime maps seconds since the ramps' clock started to a
	// capacity fraction.
	RampByTime []TimePoint `json:"rampByTime,omitempty"`
	// RampByRequests maps requests handled to a capacity fraction. It may
	// only ever lower this ramp's factor below what its time axis has
	// already reached (AD-25), and requires RampByTime beside it.
	RampByRequests []RequestPoint `json:"rampByRequests,omitempty"`
}

// TimePoint is one point on a ramp's time axis: At is a Go duration
// string, Capacity a fraction in (0, 1].
type TimePoint struct {
	At       string  `json:"at"`
	Capacity float64 `json:"capacity"`
}

// RequestPoint is one point on a ramp's request-count axis: At is a count
// of requests handled, Capacity a fraction in (0, 1].
type RequestPoint struct {
	At       int64   `json:"at"`
	Capacity float64 `json:"capacity"`
}

// Load reads and strictly unmarshals the warm-up config at path. A
// missing file or malformed YAML is reported as-is here; field-level
// validation is Validate's separate, later job -- the same split
// cmd/profile-runner's loadProfile/validateProfile uses, and the same one
// k8sclient.LoadMetadata/Validate uses.
//
// Strict, like loadProfile and unlike LoadMetadata: a misspelled key
// (`rampByTimes`, `capacitiy`) must be rejected rather than silently
// ignored. An ignored key here means a pod running a different warm-up
// curve than the operator wrote, with nothing anywhere saying so -- and
// the whole point of the dial is that the curve is known.
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read warm-up config %q: %w", path, err)
	}

	var cfg Config
	if err := yaml.UnmarshalStrict(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse warm-up config %q: %w", path, err)
	}
	return cfg, nil
}

// Validate reports the first rule c breaks, naming the offending field.
// It is the load-time half of AD-25's doubly-enforced checks: the chart's
// templates/_warmup.tpl refuses to render the same violations, so neither
// a chart value nor a hand-written ConfigMap can get a bad dial into a
// pod.
//
// Exported separately from New so the chart test can unmarshal the
// rendered ConfigMap into a Config and run exactly this -- the one
// assertion that stops the guard template and this loader drifting apart.
func (c Config) Validate() error {
	_, err := c.compile()
	return err
}

// New returns middleware that applies c's dial to the handler it wraps,
// and logs the pod's entry into `ready-warming` as it is built.
//
// **It blocks for the configured startup burn before it returns**, which
// is the whole point of that knob: the burn is traffic-independent boot
// cost, so it is paid before this pod serves anything. ctx is what stops
// it -- pass the process's signal context, and install that context
// ABOVE this call, or a SIGTERM arriving mid-burn reaches nothing.
//
// It must be installed INSIDE metricsmw (AD-25), so the cost it adds is
// measured, and it must never see a probe or scrape route. In practice
// that means wrapping the domain route's own handler rather than the mux
// metricsmw wraps: metricsmw resolves its `route` label by type-asserting
// what it wraps to *http.ServeMux (metricsmw.resolveRoute), so a dial
// inserted between metricsmw and the mux would silently turn every route
// label into "unknown" -- an AD-4 label change the dial is explicitly not
// allowed to make.
func New(ctx context.Context, service string, cfg Config) (func(http.Handler) http.Handler, error) {
	d, err := newDial(ctx, service, cfg, time.Now, os.Stdout)
	if err != nil {
		return nil, err
	}
	return d.middleware, nil
}

// axis is one compiled table: points sorted by increasing at, where at is
// seconds for a time axis and a request count for a request axis. field
// names the axis in every message about it.
type axis struct {
	field  string
	points []point
}

type point struct {
	at       float64
	capacity float64
}

// ramp is one compiled knob.
type ramp struct {
	knob       string
	byTime     *axis
	byRequests *axis
}

// plan is a compiled, ready-to-read Config.
type plan struct {
	startupDelay time.Duration
	// startupBurn is CPU time, not wall clock -- see Config.StartupBurn.
	startupBurn time.Duration
	cpu         *ramp
	requestTime *ramp // nil when the optional knob is not configured
}

// factors is one evaluation of every configured knob. It is a struct
// rather than a map because it is read on the request path.
type factors struct {
	cpu            float64
	requestTime    float64
	hasRequestTime bool
}

// compile validates c and returns it in the form the dial reads. Rules
// are checked in a fixed order so the first violation wins and the
// message is stable, after k8sclient.Validate's shape.
func (c Config) compile() (*plan, error) {
	if !c.Enabled {
		return nil, errors.New("enabled must be true: this file is only rendered and mounted for a service whose warm-up dial is on, so `enabled: false` here would install a dial that does nothing -- turn the dial off in values.yaml instead, which removes the ConfigMap key, the volume and the --warmup-config argument entirely")
	}

	delay, err := parseOptionalDuration("startupDelay", c.StartupDelay)
	if err != nil {
		return nil, err
	}

	burn, err := parseOptionalDuration("startupBurn", c.StartupBurn)
	if err != nil {
		return nil, err
	}

	// The CPU knob is mandatory and primary (AD-25): it is the only
	// mechanism that lowers served rate and raises CPU use together.
	// Checked before the request-time knob so "request-time knob alone"
	// fails on the missing primary knob rather than on something subtler.
	if rampIsEmpty(c.CPU) {
		return nil, fmt.Errorf("%s: a per-request CPU ramp is mandatory and must carry at least one axis of points. It is the only knob that lowers served rate and raises CPU use at once, so served-rate-per-CPU falls -- which is what the warmed judgement reads. A request-time ramp on its own raises served-rate-per-CPU and would make a cold pod read as warm", knobCPU)
	}

	cpu, err := compileRamp(knobCPU, c.CPU)
	if err != nil {
		return nil, err
	}
	if err := rejectNoOp(cpu); err != nil {
		return nil, err
	}

	p := &plan{startupDelay: delay, startupBurn: burn, cpu: cpu}

	if !rampIsEmpty(c.RequestTime) {
		rt, err := compileRamp(knobRequestTime, c.RequestTime)
		if err != nil {
			return nil, err
		}
		if err := rejectNoOp(rt); err != nil {
			return nil, err
		}
		p.requestTime = rt
	}
	return p, nil
}

// rejectNoOp refuses a configured ramp whose every point is capacity 1.
// For the CPU knob that is AD-25's explicit rule: such a table satisfies
// "CPU is the primary knob" while leaving served-rate-per-CPU rising,
// which is the precise outcome the rule exists to prevent. For the
// optional request-time knob the rule is the same one for a second
// reason -- a cost-free ramp still gates `plan.complete`, so the declared
// `warm` would arrive when that do-nothing ramp's last point is reached
// rather than when the only ramp imposing cost converges, making the
// declared marker later than the behaviour it claims to describe.
func rejectNoOp(r *ramp) error {
	if r.hasPointBelowOne() {
		return nil
	}
	return fmt.Errorf("%s: every point in this ramp has capacity 1, so it imposes no cost at all. A cost-free ramp is a legal no-op that still delays the declared `warm` until its own last point, and on the mandatory cpu knob it also leaves served-rate-per-CPU rising, so a cold pod reads as warm. Give the ramp at least one point below 1, or remove it", r.knob)
}

// parseOptionalDuration accepts an absent value as zero and otherwise
// requires a Go duration that is not negative, naming field in every
// message. Modelled on cmd/profile-runner's parsePositiveDuration, but
// zero is legal here: no delay and no burn are the off positions of
// those knobs, not mistakes.
//
// One rule set shared by both sibling keys (`startupDelay` and
// `startupBurn`), each naming itself: two copies of "parses, and is not
// negative" is how one of them ends up accepting something the other
// rejects, and the chart's guard template enforces a single rule for
// both.
func parseOptionalDuration(field, raw string) (time.Duration, error) {
	if raw == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s %q is not a valid duration: %w", field, raw, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("%s %q must not be negative", field, raw)
	}
	return d, nil
}

func rampIsEmpty(r *Ramp) bool {
	return r == nil || (len(r.RampByTime) == 0 && len(r.RampByRequests) == 0)
}

// compileRamp parses and validates one knob's table(s).
func compileRamp(knob string, r *Ramp) (*ramp, error) {
	out := &ramp{knob: knob}

	if len(r.RampByTime) > 0 {
		pts := make([]point, len(r.RampByTime))
		for i, tp := range r.RampByTime {
			at, err := time.ParseDuration(tp.At)
			if err != nil {
				return nil, fmt.Errorf("%s.rampByTime[%d].at %q is not a valid duration: %w", knob, i, tp.At, err)
			}
			if at < 0 {
				return nil, fmt.Errorf("%s.rampByTime[%d].at %q must not be negative", knob, i, tp.At)
			}
			pts[i] = point{at: at.Seconds(), capacity: tp.Capacity}
		}
		a := &axis{field: knob + ".rampByTime", points: pts}
		if err := a.validate(); err != nil {
			return nil, err
		}
		out.byTime = a
	}

	if len(r.RampByRequests) > 0 {
		// Convergence is guaranteed by the time axis alone (AD-25): the
		// request axis advances only while traffic arrives, so a pod that
		// stops receiving requests would hold its request-axis factor --
		// and therefore this ramp's factor -- below 1 forever.
		if out.byTime == nil {
			return nil, fmt.Errorf("%s.rampByRequests is configured without %s.rampByTime, which is mandatory whenever the request axis is used: the request axis advances only while traffic arrives, so a pod that stops receiving requests would never converge to warm. The request axis may only lower this ramp's factor below what its time axis has already reached", knob, knob)
		}
		pts := make([]point, len(r.RampByRequests))
		for i, rp := range r.RampByRequests {
			if rp.At < 0 {
				return nil, fmt.Errorf("%s.rampByRequests[%d].at %d must not be negative", knob, i, rp.At)
			}
			pts[i] = point{at: float64(rp.At), capacity: rp.Capacity}
		}
		a := &axis{field: knob + ".rampByRequests", points: pts}
		if err := a.validate(); err != nil {
			return nil, err
		}
		out.byRequests = a
	}

	return out, nil
}

// validate enforces every rule one table must obey, in a fixed order.
func (a *axis) validate() error {
	if len(a.points) < 2 {
		return fmt.Errorf("%s has %d point(s): a ramp needs at least 2 to represent a change in capacity at all (one point is a constant, which is not a ramp)", a.field, len(a.points))
	}
	for i, p := range a.points {
		if p.capacity <= 0 || p.capacity > 1 {
			return fmt.Errorf("%s[%d].capacity = %v must be in (0, 1]: it is a fraction of the pod's own normal serving capacity, so 0 would mean a pod that never serves and anything above 1 would mean a cold pod faster than a warm one", a.field, i, p.capacity)
		}
		if i > 0 {
			if p.at <= a.points[i-1].at {
				return fmt.Errorf("%s[%d].at = %v is not greater than %s[%d].at = %v: the points must be given in strictly increasing order along the axis, since they are interpolated between in the order written", a.field, i, p.at, a.field, i-1, a.points[i-1].at)
			}
			if p.capacity < a.points[i-1].capacity {
				return fmt.Errorf("%s[%d].capacity = %v is below %s[%d].capacity = %v: a warm-up ramp only ever gains capacity, so a point below its predecessor is a table written out of order", a.field, i, p.capacity, a.field, i-1, a.points[i-1].capacity)
			}
		}
	}
	if last := a.points[len(a.points)-1]; last.capacity != 1 {
		return fmt.Errorf("%s's last point has capacity %v, not 1: every ramp must converge to warm, so the last point is the one place the table is not free -- otherwise the pod stays permanently below capacity and never declares warm, which is a configuration mistake rather than a slow warm-up", a.field, last.capacity)
	}
	return nil
}

// hasPointBelowOne reports whether this knob imposes any real cost
// anywhere. One axis supplying the cost is enough: where both are
// configured the factor is their minimum, so a table that is all 1s on
// one axis still carries the other's cost.
func (r *ramp) hasPointBelowOne() bool {
	for _, a := range []*axis{r.byTime, r.byRequests} {
		if a == nil {
			continue
		}
		for _, p := range a.points {
			if p.capacity < 1 {
				return true
			}
		}
	}
	return false
}

// at interpolates this table at x. Before the first point the first
// point's value holds; at or past the last point the last point's value
// is returned exactly, so float error never decides whether a ramp has
// converged (the lesson cmd/profile-runner's expandRamp records at its
// own endpoint-pinning).
func (a *axis) at(x float64) float64 {
	if x <= a.points[0].at {
		return a.points[0].capacity
	}
	last := a.points[len(a.points)-1]
	if x >= last.at {
		return last.capacity
	}
	for i := 1; i < len(a.points); i++ {
		hi := a.points[i]
		if x > hi.at {
			continue
		}
		lo := a.points[i-1]
		// No zero-width-segment case: validate enforces strictly
		// increasing `at`, so hi.at > lo.at always holds here.
		return lo.capacity + (hi.capacity-lo.capacity)*(x-lo.at)/(hi.at-lo.at)
	}
	// Unreachable -- the x >= last.at check above already covers it -- but
	// Go requires a return here.
	return last.capacity
}

// factor evaluates one knob. Where both axes are configured the factor is
// the lower of the two, so a pod is only as warm as its less-advanced
// axis (AD-25).
func (r *ramp) factor(elapsed time.Duration, handled int64) float64 {
	f := 1.0
	if r.byTime != nil {
		f = min(f, r.byTime.at(elapsed.Seconds()))
	}
	if r.byRequests != nil {
		f = min(f, r.byRequests.at(float64(handled)))
	}
	return f
}

// complete reports whether every configured axis of this knob has reached
// its last point.
func (r *ramp) complete(elapsed time.Duration, handled int64) bool {
	if r.byTime != nil && elapsed.Seconds() < r.byTime.points[len(r.byTime.points)-1].at {
		return false
	}
	if r.byRequests != nil && float64(handled) < r.byRequests.points[len(r.byRequests.points)-1].at {
		return false
	}
	return true
}

func (p *plan) factorsAt(elapsed time.Duration, handled int64) factors {
	f := factors{cpu: p.cpu.factor(elapsed, handled)}
	if p.requestTime != nil {
		f.requestTime = p.requestTime.factor(elapsed, handled)
		f.hasRequestTime = true
	}
	return f
}

// complete is the declared-warm condition: the LATEST of the configured
// ramps, not the first (the human's decision on Open Question 1 -- a pod
// is only as warm as its less-advanced axis, so it is only as warm as its
// less-advanced knob either).
func (p *plan) complete(elapsed time.Duration, handled int64) bool {
	if !p.cpu.complete(elapsed, handled) {
		return false
	}
	if p.requestTime != nil && !p.requestTime.complete(elapsed, handled) {
		return false
	}
	return true
}

// dial is one service's live warm-up state.
type dial struct {
	service string
	pod     string
	plan    *plan

	// now is the ramps' clock, and the module's first injectable clock
	// seam. It exists because a real-time test of a 45s ramp would be
	// unusable. The per-request CPU burn, the request-time wait and the
	// startup CPU burn deliberately do NOT use it: they consume real
	// resources by definition, and a burn measured against a frozen fake
	// clock would never terminate. The startup burn is metered against
	// this process's own consumed CPU time, which is not a clock this
	// seam could fake either.
	now   func() time.Time
	start time.Time

	logMu sync.Mutex
	out   io.Writer

	// warm latches once every ramp has converged, and is the one atomic
	// read that short-circuits the whole dial afterwards.
	warm atomic.Bool
	// requests counts requests this dial has handled, which is the
	// request axis's clock.
	requests atomic.Int64

	// ewma is the inner handler's own duration, the dial's own burn
	// excluded -- the pod's own measurement of what a request costs it,
	// so no throughput or capacity constant is ever configured or
	// invented (AD-25).
	ewmaMu    sync.Mutex
	ewmaNanos float64
	samples   int64
}

// newDial compiles cfg, pays the configured startup burn, and emits the
// pod's `ready-warming` line. now and out are parameters rather than
// fixed so the package's own tests can drive a 45s ramp instantly and
// read the stage lines back; New supplies time.Now and os.Stdout.
//
// ctx stops the burn. It is the process's signal context in production,
// which is why all three dialled binaries install that context above
// their warmup.Middleware call.
func newDial(ctx context.Context, service string, cfg Config, now func() time.Time, out io.Writer) (*dial, error) {
	p, err := cfg.compile()
	if err != nil {
		return nil, fmt.Errorf("warm-up config for %s: %w", service, err)
	}

	// os.Hostname() is the pod name under Kubernetes, so the stage lines
	// identify the pod without a new environment variable (env vars in
	// this repo carry secrets only, AD-26's own config conventions).
	pod, err := os.Hostname()
	if err != nil || pod == "" {
		// Logged rather than swallowed: `pod` is the join key Story 5's
		// scale-out delay tool matches these lines against the Kubernetes
		// API by, so two pods that both failed this call are
		// indistinguishable in the record and the reason would otherwise
		// appear nowhere at all.
		log.Printf("%s: warm-up dial: cannot read the pod name from os.Hostname() (err=%v, value=%q); stage lines will report pod %q and cannot be joined to a pod", service, err, pod, unknownPod)
		pod = unknownPod
	}

	d := &dial{
		service: service,
		pod:     pod,
		plan:    p,
		now:     now,
		out:     out,
	}

	// The startup burn BLOCKS, and it blocks here -- before the caller
	// has a handler to serve with, so before the HTTP server starts.
	// A burning pod therefore answers nothing at all: a probe connection
	// sits unanswered in the accept backlog and the service's own
	// readiness budget (~12s at the chart's defaults) is the whole
	// protection, which is exactly what the chart's render-time guard
	// bounds the burn against (AD-26).
	//
	// Blocking rather than running concurrently with the server is a
	// determinism choice: wall clock is then exactly burn / CPU limit, so
	// the guard's arithmetic is exact, and this is the one seam all three
	// binaries already have.
	var burn burnResult
	if p.startupBurn > 0 {
		// Said BEFORE the burn, because during it this pod answers
		// nothing: without this line a pod deliberately deaf for seconds
		// produces no output at all while it is deaf, which is exactly
		// when an operator is reading its logs, and a hang looks
		// identical. Deliberately a plain log.Printf and NOT a stage
		// line: whether a dialled pod may emit AD-24's `starting` itself
		// is an open architecture question (AD-24 has `pending` and
		// `starting` read from the Kubernetes API by CAP-3's tool), and
		// it is deferred rather than answered here -- see
		// deferred-work.md. The stage vocabulary is not extended by this
		// line and nothing parses it.
		log.Printf("%s: warm-up dial: burning %s of CPU time before serving anything; this pod will not answer any request, including a probe, until that finishes", service, p.startupBurn)
		burn, err = burnCPUTime(ctx, p.startupBurn)
		if err != nil {
			return nil, fmt.Errorf("warm-up config for %s: startup CPU burn: %w", service, err)
		}
	}

	// The ramps' clock starts AFTER the burn, not before it. The burn is
	// boot cost rather than warm-up progress: a pod that spent 12s of
	// wall clock burning has made no progress at all down a ramp whose
	// first point is the capacity it serves at, so starting the clock
	// before the burn would silently spend part of every configured ramp
	// on work the ramp does not describe.
	d.start = now()

	// Readiness is never gated on warm-up, so the pod is Ready from its
	// first instant and this is where its dialled life begins -- inside
	// `ready-warming`, with one later transition to `warm` and no stages
	// of the dial's own in between (AD-24).
	detail := "warm-up dial started; readiness is not gated on warm-up, so this pod is Ready while warming"
	if p.startupDelay > 0 {
		detail = fmt.Sprintf("%s; a startup delay of %s holds every ramp at its first point before the ramps' clock starts", detail, p.startupDelay)
	}
	if p.startupBurn > 0 {
		// Carried in the free-form detail, never as a new machine-readable
		// field: deferred-work.md records that the stage lines'
		// parser-facing field set belongs to Story 8.5, the consumer that
		// defines what it needs.
		//
		// Both figures are reported, and they are different measurements:
		// the CPU-seconds CONFIGURED (what the chart's guard divided by the
		// CPU limit) and the wall clock the burn actually SPENT. Reporting
		// only one of them would make the conversion the guard assumes
		// unverifiable from the record.
		if burn.completed {
			detail = fmt.Sprintf("%s; a startup CPU burn ran to completion before the HTTP server started: %s of CPU time configured, %s of wall clock spent", detail, p.startupBurn, burn.wall)
		} else {
			// Never reported as a finished burn: the stage line is the
			// record Story 8.5 parses, and a false completion claim is a
			// defect in the record itself.
			detail = fmt.Sprintf("%s; a startup CPU burn was ABANDONED when its context was cancelled: %s of CPU time configured, %s of CPU time consumed, %s of wall clock spent", detail, p.startupBurn, burn.consumed, burn.wall)
		}
	}
	// Logged at the ramps' clock's own zero rather than at "now": the
	// two differ by the few hundred nanoseconds between d.start and this
	// line, which is enough to turn a table's first point of 0.25 into
	// 0.2500000001 in a record a tool parses and a report overlays.
	d.logStage(StageReadyWarming, detail, -p.startupDelay, 0)
	return d, nil
}

// middleware is the dial itself.
func (d *dial) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// One atomic read is the whole cost of a warm pod: no clock read,
		// no interpolation, no counter, no EWMA. Past this point the
		// request path is byte-for-byte what it is with the dial off.
		if d.warm.Load() {
			next.ServeHTTP(w, r)
			return
		}

		// One snapshot of the request axis, claimed up front and used for
		// both decisions this request makes. Reading it twice -- sizing
		// the cost from the count before this request and judging
		// convergence from the count after it -- makes the two disagree,
		// and under concurrency the gap is the whole in-flight count, so
		// the axis a request pays on lags the axis that declares it warm.
		handled := d.requests.Add(1)
		elapsed := d.elapsed()
		f := d.plan.factorsAt(elapsed, handled)

		// s is the pod's own EWMA of what the inner handler costs. With no
		// sample yet (the very first request) there is nothing to scale,
		// so that request pays nothing and only contributes its sample.
		if s := d.handlerCost(); s > 0 {
			// Cost goes BEFORE the inner handler so the client sees the
			// latency, not just metricsmw.
			if f.cpu < 1 {
				burnCPU(r.Context(), extraCost(f.cpu, s))
			}
			// Derived from the request-time factor alone, never from the
			// CPU factor: the two knobs are separate clocks.
			if f.hasRequestTime && f.requestTime < 1 {
				waitFor(r.Context(), extraCost(f.requestTime, s))
			}
		}

		inner := time.Now()
		// Deferred so a panicking handler still advances the request axis
		// and still contributes its duration, for the same reason
		// metricsmw records duration through a defer: a lost sample for a
		// slow, crashing request biases the measurement exactly when it
		// matters. The panic propagates untouched -- no recover here.
		defer func() {
			d.observe(time.Since(inner))
			d.checkWarm(handled)
		}()
		next.ServeHTTP(w, r)
	})
}

// elapsed is time on the ramps' clock: real time since the dial started,
// less the startup delay, so every ramp holds at its first point for that
// long. It is deliberately allowed to go negative during the delay -- an
// axis reads anything at or below its first point as that first point, so
// the hold needs no special case.
func (d *dial) elapsed() time.Duration {
	return d.now().Sub(d.start) - d.plan.startupDelay
}

// extraCost turns a capacity factor into the extra cost one request pays:
// at f = 0.5 a request costs about twice its warm cost, at f = 1 nothing.
// The multiplier is bounded by the table itself, since every capacity is
// in (0, 1].
func extraCost(f float64, s time.Duration) time.Duration {
	if f >= 1 {
		return 0
	}
	return time.Duration((1/f - 1) * float64(s))
}

// handlerCost reads the EWMA, or 0 when no sample has been taken yet.
//
// Two biases in this estimate, named rather than left to be rediscovered:
//
//   - It is **seeded from the first sample, which is the coldest one** --
//     the first request through a fresh pod pays every real cold cost
//     (an empty Redis cache, a first Postgres round trip, a cold
//     connection), so the dial's own multiplier is applied to a figure
//     above the pod's steady-state cost for the first requests of its
//     life, at exactly the point in the ramp where the multiplier is
//     largest.
//   - At alpha = 1/8 **one outlier propagates for tens of requests**: a
//     single 100ms sample still carries ~1% of its weight 35 requests
//     later, so a GC pause or a slow downstream call inflates the cost
//     every following request pays, not just its own.
//
// Both are properties of using the pod's own measurement rather than a
// configured capacity figure (AD-25), which is the trade this takes
// knowingly: no invented constant, at the price of an estimate that is
// not stationary.
func (d *dial) handlerCost() time.Duration {
	d.ewmaMu.Lock()
	defer d.ewmaMu.Unlock()
	if d.samples == 0 {
		return 0
	}
	return time.Duration(d.ewmaNanos)
}

// observe folds one inner-handler duration into the EWMA.
//
// sample is the inner handler's **wall-clock** duration, which on
// cmd/frontend includes its two sequential downstream calls to catalog
// and checkout -- it is not the handler's own CPU time and not its own
// work alone. So a dialled catalog inflates frontend's `s`, and
// therefore frontend's own burn, even with frontend's dial left at a
// mild factor; a run that dials two services on the same edge is not two
// independent treatments. Measuring only frontend's own work would need a
// seam through its downstream client that does not exist.
//
// A request's **own** burn and wait are outside the measured interval by
// construction (they run before `inner` is taken), so the cost does not
// compound on itself through its own sample. That is narrower than it may
// read: **concurrent** requests' burns do reach this sample, because they
// contend for the same container CPU limit, so under load the measured
// inner duration rises with the dial's own activity and the next
// request's cost rises with it. The feedback is damped rather than
// absent -- alpha = 1/8 and a factor above 0.5 leave the recurrence
// converging -- but it is there, and it is why the package's tests pin
// that handlerCost stays bounded across a run rather than only pinning
// one request's cost.
func (d *dial) observe(sample time.Duration) {
	d.ewmaMu.Lock()
	defer d.ewmaMu.Unlock()
	if d.samples == 0 {
		d.ewmaNanos = float64(sample)
	} else {
		d.ewmaNanos += ewmaAlpha * (float64(sample) - d.ewmaNanos)
	}
	d.samples++
}

// checkWarm declares `warm` the first time every configured ramp has
// converged. The declaration is latched by the same atomic the
// short-circuit reads, so it is logged exactly once however many requests
// cross the line together.
//
// It runs on the request path, which is the honest place for it: the
// request axis only advances when a request arrives, and a pod receiving
// no traffic has no warm-up to measure. A dialled pod that is never asked
// to serve therefore logs `ready-warming` and nothing after it.
func (d *dial) checkWarm(handled int64) {
	elapsed := d.elapsed()
	if !d.plan.complete(elapsed, handled) {
		return
	}
	if !d.warm.CompareAndSwap(false, true) {
		return
	}
	// The same elapsed that decided the transition is what the line
	// reports, so the record cannot disagree with the decision.
	d.logStage(StageWarm, "every configured ramp has reached capacity 1; declared only -- measurement is the sole authority on whether this pod is warm", elapsed, handled)
}

// stageLine is one structured stage-change log line. These are the only
// JSON lines a domain service writes (it otherwise uses log.Printf), and
// that is deliberate: the architecture's logging convention is structured
// JSON, and this is the first log in the project that a tool parses
// rather than a human reads. Story 5's parser and this writer therefore
// agree on one field name and one spelling per stage.
type stageLine struct {
	TS       string             `json:"ts"`
	Service  string             `json:"service"`
	Pod      string             `json:"pod"`
	Stage    string             `json:"stage"`
	Source   string             `json:"source"`
	Capacity map[string]float64 `json:"capacity_factor"`
	Detail   string             `json:"detail,omitempty"`
}

// logStage writes one stage line, reporting the capacity factors at the
// elapsed/handled position the caller decided the transition from --
// passed in rather than re-read, so a line can never report a moment
// other than the one it describes.
//
// Every line the dial writes carries source "declared": the dial can only
// ever declare a stage, never measure one (AD-24), and the distinction has
// to be legible in the record itself rather than inferred from which
// component wrote it.
func (d *dial) logStage(stage, detail string, elapsed time.Duration, handled int64) {
	f := d.plan.factorsAt(elapsed, handled)
	caps := map[string]float64{knobCPU: f.cpu}
	if f.hasRequestTime {
		caps[knobRequestTime] = f.requestTime
	}

	raw, err := json.Marshal(stageLine{
		TS:       d.now().UTC().Format(time.RFC3339Nano),
		Service:  d.service,
		Pod:      d.pod,
		Stage:    stage,
		Source:   SourceDeclared,
		Capacity: caps,
		Detail:   detail,
	})
	if err != nil {
		// Nothing in stageLine can fail to marshal; a log line is never
		// worth failing a request over if that ever changes.
		return
	}

	d.logMu.Lock()
	defer d.logMu.Unlock()
	_, _ = d.out.Write(append(raw, '\n'))
}

// burnCPU consumes budget of CPU before returning, stopping early if ctx
// is cancelled.
//
// It busy-loops on purpose, which runs against this module's own habit of
// treating a spin as something to avoid (internal/controlplane/workloadgen
// comments at the pacer and the rate-change path all say so) and against
// how CPU stress is produced elsewhere in the project -- faultinject
// delegates that to stress-ng in an ephemeral container, never in
// process. Both are right for their cases and this is right for its own:
// the whole purpose here is to make THIS pod's own CPU accounting show
// the cost, inside the container the warmed judgement measures, on the
// goroutine serving the request so the client sees the latency too. A
// sleep would move latency without CPU and make a cold pod read as warm
// (AD-25); an ephemeral container's CPU lands outside the measurement.
//
// It uses real time, not the dial's injectable clock: burning CPU against
// a frozen clock would never terminate.
//
// **budget is wall-clock, not CPU-seconds, and that is an approximation
// with a known regime where it breaks down.** The loop returns once the
// wall-clock deadline passes, so it delivers a full budget of CPU only
// while this goroutine actually holds a core for the whole interval.
// Wherever it does not -- the Go scheduler descheduling it, the node
// oversubscribed, or (the case that matters here) CFS throttling the
// container at its CPU limit, which at the chart's 250m limit means the
// cgroup is runnable for roughly a quarter of each period -- the burn
// returns having consumed a fraction of its budget while the client still
// waited the whole of it. Under throttling the mechanism therefore
// degrades from "extra CPU" toward "extra latency", which is the one
// thing AD-25 says a warm-up cost must not be on its own.
//
// It is left as wall-clock deliberately. Measuring this goroutine's own
// CPU time has no cheap portable primitive, and the alternative -- a
// per-thread clock read in the inner loop -- would cost more than the
// work it meters. Two things make the approximation tolerable: the burn
// runs on the request goroutine, so the throttling it provokes is the
// capacity reduction the dial exists to produce rather than a defect
// (Design Notes), and CAP-8's calibration measures the achieved curve
// rather than trusting the configured one. Anything that reads the
// configured factor as a CPU-seconds guarantee is reading more than this
// delivers.
func burnCPU(ctx context.Context, budget time.Duration) {
	if budget <= 0 {
		return
	}
	deadline := time.Now().Add(budget)

	var acc uint64
	for slabs := 0; ; slabs++ {
		// A fixed slab of arithmetic between clock reads: without it this
		// would be a loop that mostly reads the clock rather than one
		// that mostly consumes CPU.
		for i := 0; i < burnSlabIterations; i++ {
			acc = acc*6364136223846793005 + 1442695040888963407
		}
		if !time.Now().Before(deadline) {
			break
		}
		if slabs%burnCtxCheckSlabs == 0 && ctx.Err() != nil {
			break
		}
	}
	burnSink.Add(acc)
}

// burnSink keeps burnCPU's arithmetic observable so a future compiler
// cannot decide the slab is dead code and optimise the burn away.
var burnSink atomic.Uint64

// burnResult is what one startup burn actually did. consumed and wall are
// separate measurements on purpose: the configured figure is CPU-seconds,
// the probe deadline it is bounded against is wall clock, and the whole
// correctness of the chart's guard is the claim that the two are related
// by the container's CPU limit. A record carrying only one of them cannot
// be checked against that claim.
type burnResult struct {
	consumed  time.Duration // CPU time actually burned
	wall      time.Duration // wall clock it took to burn it
	completed bool          // false when ctx cancelled the burn early
}

// burnCPUTime burns budget of this PROCESS'S OWN CPU TIME, stopping early
// if ctx is cancelled, and reports what it did.
//
// **Why wall clock will not do, and why this cannot reuse burnCPU.**
// burnCPU (the per-request knob's burn) bounds itself by a time.Now()
// deadline, so handed a figure it spends that much WALL CLOCK and
// delivers only `limit x figure` CPU-seconds. That is fine for its own
// job -- its figure is derived from a measured wall-clock handler
// duration -- but it is wrong for this one. The startup burn's figure is
// CPU-seconds by definition (Config.StartupBurn), because the chart's
// render-time guard converts it to a wall-clock cost by dividing by the
// rendered CPU limit and compares that against the service's own probe
// budget (AD-26). A wall-clock-bounded loop breaks that model in both
// directions: below one core it over-rejects, and above one core it
// UNDER-rejects -- dividing by 2 models half the wall clock a wall-clock
// loop actually spends, so `limits.cpu: 2` with a 20s burn renders while
// leaving the pod deaf 8s past its budget. Metering against consumed CPU
// time is what makes `burn / limit` the true conversion.
//
// **The divisor still needs a cap at one core, and the chart applies
// one.** This burn is a single goroutine, so it cannot accrue more than
// one CPU-second per wall-clock second however many cores the limit
// allows: at `limits.cpu: 2` a 20s burn blocks ~20s, not 10s. Dividing by
// the raw figure above one core would model LESS wall clock than really
// elapses, which is the same inverted-safety direction a wall-clock burn
// fails in. templates/_warmup.tpl's validateBurn therefore caps the
// divisor at 1.0 before dividing, and offers "raise limits.cpu" as a
// remedy only while a bigger limit can still help.
//
// Metering is process-wide (RUSAGE_SELF) rather than per-goroutine. That
// is the right unit for the cgroup the chart's bound reasons about, but
// it is not free of other work: `cmd/catalog` has its pgx pool and Redis
// client connected and `cmd/checkout` its NATS/JetStream connection
// before warmup.Middleware is reached, and the garbage collector runs
// throughout. Any CPU those goroutines spend counts toward this budget,
// so the burn's own goroutine delivers slightly LESS arithmetic than the
// figure configured -- the pod is still occupied for the configured
// CPU-seconds, which is what the probe deadline cares about, but a
// caller must not read the figure as "this much work by this one
// goroutine". CFS throttles the whole cgroup on the same process-wide
// basis, which is why that unit is the useful one here.
//
// It busy-loops for the same reasons burnCPU does -- see that function --
// and checks ctx as often, so a SIGTERM mid-burn stops it promptly
// instead of holding the process for the rest of the budget.
func burnCPUTime(ctx context.Context, budget time.Duration) (burnResult, error) {
	wallStart := time.Now()
	base, err := processCPUTime()
	if err != nil {
		// Loud rather than silent: a burn that cannot be metered is a
		// burn whose cost nobody knows, and the alternative (fall back to
		// wall clock) is the precise unit confusion this function exists
		// to remove. The caller turns this into a startup failure naming
		// the field.
		return burnResult{wall: time.Since(wallStart)}, err
	}

	var acc uint64
	var consumed time.Duration
	completed := false
	for slabs := 0; ; slabs++ {
		for i := 0; i < burnSlabIterations; i++ {
			acc = acc*6364136223846793005 + 1442695040888963407
		}
		// Read CPU time every burnCPUReadSlabs slabs rather than every
		// slab: getrusage is a syscall, and reading it per slab would
		// turn a burn into a loop that mostly makes syscalls. One read
		// interval plus the kernel's own accounting granularity bounds
		// the overshoot.
		if slabs%burnCPUReadSlabs == 0 {
			now, cpuErr := processCPUTime()
			if cpuErr != nil {
				return burnResult{consumed: consumed, wall: time.Since(wallStart)}, cpuErr
			}
			consumed = now - base
			if consumed >= budget {
				completed = true
				break
			}
		}
		if slabs%burnCtxCheckSlabs == 0 && ctx.Err() != nil {
			break
		}
	}
	burnSink.Add(acc)
	if !completed {
		// consumed is only refreshed every burnCPUReadSlabs slabs, so a
		// burn cancelled before its first read would otherwise report 0s
		// into the ABANDONED stage line Story 5's parser reads -- a
		// record saying nothing was spent when something was. Best
		// effort: a failed read here leaves the last figure rather than
		// turning an already-cancelled burn into a startup failure.
		if now, cpuErr := processCPUTime(); cpuErr == nil {
			consumed = now - base
		}
	}
	return burnResult{consumed: consumed, wall: time.Since(wallStart), completed: completed}, nil
}

// processCPUTime reports this process's own consumed CPU time (user +
// system).
//
// syscall.Getrusage from the standard library rather than
// golang.org/x/sys/unix: it is the same call, needs no dependency
// promoted out of go.mod's indirect block, and is already what this
// package's own tests use to assert that a burn is CPU rather than a
// sleep. Its resolution is the kernel's accounting granularity (a timer
// tick on a tick-accounted kernel, so single-digit milliseconds), which
// is far finer than any burn worth configuring and is why the burn's
// budget is compared rather than waited on.
func processCPUTime() (time.Duration, error) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0, fmt.Errorf("read this process's own consumed CPU time (getrusage): %w", err)
	}
	return timevalDuration(ru.Utime) + timevalDuration(ru.Stime), nil
}

func timevalDuration(tv syscall.Timeval) time.Duration {
	return time.Duration(tv.Sec)*time.Second + time.Duration(tv.Usec)*time.Microsecond
}

// waitFor waits for d, or until ctx is cancelled -- the request-time
// knob's cost, for cold-start costs that are waiting rather than working.
// Modelled on internal/startup/retry.go's select on ctx.Done(), so a
// client that gives up mid-cost stops paying promptly instead of holding
// the goroutine for the full wait.
func waitFor(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// Middleware is what a dialled binary's flag handling reduces to: it
// turns the value of --warmup-config into the middleware list a handler
// constructor takes, loading and validating the file on the way.
//
// An empty path means the dial is off, and off means the middleware is
// not installed at all -- not installed as a pass-through, not installed
// with every factor pinned at 1. The returned list is empty, the handler
// constructor wraps nothing, and the request path is byte-for-byte what
// it was before this package existed. Keeping that in one place is why
// all three binaries call this rather than each writing the same five
// lines.
//
// Any problem with the file is returned here, before the listener is
// ever served: a dialled service fails fast at startup naming the
// offending field rather than serving an unknown curve.
//
// **This call BLOCKS for the configured startup burn**, so ctx must
// already be cancellable by the time it is reached -- in all three
// dialled binaries that means signal.NotifyContext is installed ABOVE
// this call. With the dial off (an empty path) there is no burn, no
// middleware and no use made of ctx at all.
func Middleware(ctx context.Context, service, path string) ([]func(http.Handler) http.Handler, error) {
	if path == "" {
		return nil, nil
	}
	cfg, err := Load(path)
	if err != nil {
		return nil, err
	}
	mw, err := New(ctx, service, cfg)
	if err != nil {
		return nil, err
	}
	return []func(http.Handler) http.Handler{mw}, nil
}
