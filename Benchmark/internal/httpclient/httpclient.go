// Package httpclient builds the http.Client used by every high-rate
// inter-service hop (the load generator's client to frontend, and frontend's
// client to catalog/checkout) -- AD-3's connection-lifecycle rule, in one
// place.
//
// AD-3's purpose is that Kubernetes' per-connection ClusterIP load balancing
// must reach newly scaled pods within a few seconds. Its original mechanism,
// a tiny idle pool (MaxIdleConnsPerHost <= 2), achieved that by forcing a new
// connection for nearly every request above ~1000 req/s, which measurably
// exhausted a pod's ephemeral-port range within ~20s at 3000 req/s. This
// package keeps the purpose and replaces the mechanism: connections are
// pooled (sized to the caller's concurrency), but each is retired once its
// age reaches a fixed lifetime, so every connection -- and therefore every
// routing decision -- is replaced within that lifetime, at a cost of about
// concurrency/lifetime dials per second instead of one per request.
package httpclient

import (
	"context"
	"net"
	"net/http"
	"net/http/httptrace"
	"time"
)

const (
	// DefaultConnLifetime is the production connection lifetime: a
	// connection is retired after the first request that finds it this old,
	// so a newly scaled pod receives traffic within this window (AD-3: <= 5s).
	// 1s rather than the 5s ceiling because the number of connections a
	// steady load needs is small (about 6 at 1200 req/s), so which pod each
	// one lands on is random; rotating faster averages that out over a
	// measurement window (measured: the worst pod imbalance after a scale-up
	// fell from 6.9x to 2.3x), for about concurrency/lifetime extra dials per
	// second -- far below the ~470/s a pod can sustain.
	DefaultConnLifetime = 1 * time.Second
	// DefaultIdleConnTimeout is how long an unused pooled connection is kept
	// (AD-3: <= 5s). It is deliberately short: a connection is checked
	// against its lifetime only when a request picks it, so one that sits
	// idle can still carry one more request, and this timeout is what
	// evicts it instead.
	//
	// What that does and does not bound (epic-7 retro A39 corrected an
	// earlier, stronger claim here). Under sustained load -- the regime
	// AD-3 is about -- a pooled connection is idle for microseconds, so a
	// request starts on a connection no older than lifetime +
	// IdleConnTimeout (2s with both at 1s), which is the bound the
	// sustained-load test asserts. That is NOT a guarantee for every
	// request: the idle timer only evicts connections that are actually
	// idle, so a request that runs longer than IdleConnTimeout keeps its
	// connection continuously busy, and the next request can pick it at an
	// age of lifetime + that request's duration -- worst case lifetime +
	// the client Timeout, about 6s for the generator (1s + 5s), past AD-3's
	// 5s window. It degrades exactly when the target is slow, which is when
	// a scale-up is most likely in flight.
	//
	// A hard age cap at pick time is deliberately not used, because every
	// forced eviction races a request: Story 8 measured close-at-pick
	// failing about 1 request in 20k and a periodic CloseIdleConnections
	// sweep 1 in 164k. Only the transport's own idle timer is race-free, so
	// this stays the tightest bound that never errors -- it is the claim
	// about every request, not the mechanism, that was wrong.
	DefaultIdleConnTimeout = 1 * time.Second
	// DefaultMaxIdleConnsPerHost is used only when a caller leaves
	// Config.MaxIdleConnsPerHost unset: http.Transport would otherwise
	// silently fall back to 2, the very pool size that caused the dial storm
	// this package exists to prevent. Callers with a known concurrency should
	// set it explicitly.
	DefaultMaxIdleConnsPerHost = 100
)

// Config configures New and NewTransport. Zero-valued fields take the
// defaults above (Timeout excepted: zero means no client timeout, as for
// http.Client).
type Config struct {
	// ConnLifetime is the age at which a connection stops carrying new
	// requests. Overridable so tests need not wait the production 5s.
	ConnLifetime time.Duration
	// IdleConnTimeout is how long an idle pooled connection is kept.
	IdleConnTimeout time.Duration
	// MaxIdleConnsPerHost is the per-host idle pool size; size it to the
	// caller's per-host concurrency so steady load reuses connections
	// instead of dialing. The total idle pool (MaxIdleConns) is unlimited.
	MaxIdleConnsPerHost int
	// Timeout is http.Client.Timeout for clients built by New.
	Timeout time.Duration
}

// Transport is an http.RoundTripper that retires connections past their
// lifetime. Base is the underlying transport, exposed so tests can override
// its IdleConnTimeout or DialContext; a connection Base produces without this
// package's dialer (e.g. a test replaced DialContext) has an unknown age and
// is recycled by IdleConnTimeout alone.
type Transport struct {
	Base     *http.Transport
	lifetime time.Duration
}

// Lifetime returns the connection lifetime this transport enforces.
func (t *Transport) Lifetime() time.Duration { return t.lifetime }

// New builds an http.Client around NewTransport(cfg).
func New(cfg Config) *http.Client {
	return &http.Client{Transport: NewTransport(cfg), Timeout: cfg.Timeout}
}

// NewTransport builds a Transport from cfg: a clone of
// http.DefaultTransport (so proxy, dial timeout, keep-alive and TLS-handshake
// defaults are kept) with the pool settings from cfg, and its dialer wrapped
// so each connection carries its birth time.
func NewTransport(cfg Config) *Transport {
	if cfg.ConnLifetime <= 0 {
		cfg.ConnLifetime = DefaultConnLifetime
	}
	if cfg.IdleConnTimeout <= 0 {
		cfg.IdleConnTimeout = DefaultIdleConnTimeout
	}
	if cfg.MaxIdleConnsPerHost <= 0 {
		cfg.MaxIdleConnsPerHost = DefaultMaxIdleConnsPerHost
	}

	base := http.DefaultTransport.(*http.Transport).Clone()
	base.MaxIdleConns = 0 // unlimited: the per-host limit is the bound
	base.MaxIdleConnsPerHost = cfg.MaxIdleConnsPerHost
	base.IdleConnTimeout = cfg.IdleConnTimeout
	// Lifetime retirement relies on HTTP/1 connection semantics; HTTP/2
	// multiplexes every request onto one connection and is out of scope. Plain
	// http:// (every hop this package serves) is always HTTP/1.1; this stops an
	// https:// target from negotiating h2.
	base.ForceAttemptHTTP2 = false

	dial := base.DialContext
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &ageConn{Conn: conn, born: time.Now()}, nil
	}

	return &Transport{Base: base, lifetime: cfg.ConnLifetime}
}

// ageConn records when the connection was established.
type ageConn struct {
	net.Conn
	born time.Time
}

// RoundTrip sends req on a copy of it, never on req itself. When the
// connection the transport picks has reached the lifetime, the copy is marked
// so the connection is closed after this request's response: the request
// still completes normally, exactly once, and a busy connection is retired as
// soon as its next request finishes (an idle one expires via
// IdleConnTimeout).
//
// The mark is applied from a GotConn trace hook, which fires after the
// transport has chosen its connection -- and, for a request with a body,
// after the transport has snapshotted the request (setupRewindBody copies
// it), so setting Request.Close on our copy would be silently ignored. For
// requests with a body the mark is therefore a "Connection: close" header on
// a private copy of the header map (which the copy shares with the
// transport's snapshot); the server then closes the connection and the
// transport, seeing the response's Connection: close, does not reuse it.
//
// Two limits, both outside this codebase's current topology (plain http://
// straight to a Kubernetes Service, no proxy or sidecar): a peer or
// intermediary that ignores or strips Connection: close cannot be forced to
// close, and because a busy connection is never idle, IdleConnTimeout does not
// evict it either, so it would live on; and a connection this package's dialer
// did not produce as-is (an https:// target, where the transport hands the
// hook a *tls.Conn, or a proxied connection) has no known age, so its lifetime
// is not enforced and it falls back to IdleConnTimeout alone.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	hasBody := req.Body != nil && req.Body != http.NoBody

	var out *http.Request // assigned below; the hook only runs inside Base.RoundTrip
	trace := &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			ac, ok := info.Conn.(*ageConn)
			if !ok || time.Since(ac.born) < t.lifetime {
				return // unknown age, or still young
			}
			if hasBody {
				out.Header.Set("Connection", "close")
			} else {
				out.Close = true
			}
		},
	}
	out = req.WithContext(httptrace.WithClientTrace(req.Context(), trace)) // shallow copy
	if hasBody {
		// A private header map: the hook writes Connection: close into it, and
		// the caller's map must never be touched. A hand-built request can
		// arrive with a nil Header, which the hook could not write into.
		if req.Header != nil {
			out.Header = req.Header.Clone()
		} else {
			out.Header = make(http.Header)
		}
	}

	resp, err := t.Base.RoundTrip(out)
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}

// CloseIdleConnections lets http.Client.CloseIdleConnections reach the
// underlying transport.
func (t *Transport) CloseIdleConnections() { t.Base.CloseIdleConnections() }
