package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"cloudbench/internal/warmup"
)

// fakeNatsPinger is a minimal natsPinger fake, so newReadinessHandler's
// readiness logic is unit-testable with no live NATS broker needed.
type fakeNatsPinger struct {
	connected bool
}

func (f *fakeNatsPinger) IsConnected() bool { return f.connected }

func TestReadinessHandler_OKWhenConnected(t *testing.T) {
	handler := newReadinessHandler(&fakeNatsPinger{connected: true})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestReadinessHandler_ServiceUnavailableWhenDisconnected(t *testing.T) {
	handler := newReadinessHandler(&fakeNatsPinger{connected: false})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

// fakeJetStreamPublisher is a minimal jetStreamPublisher fake, so
// jetstreamPublisher's wiring to JetStream's Publish call is unit-testable
// with no live NATS/JetStream broker needed.
type fakeJetStreamPublisher struct {
	gotSubject string
	gotPayload []byte
	err        error
	calls      int
}

func (f *fakeJetStreamPublisher) Publish(_ context.Context, subject string, payload []byte, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	f.calls++
	f.gotSubject = subject
	f.gotPayload = payload
	if f.err != nil {
		return nil, f.err
	}
	return &jetstream.PubAck{Stream: "CLOUDBENCH_CHECKOUT"}, nil
}

func TestJetstreamPublisher_Publish_ForwardsSubjectAndPayload(t *testing.T) {
	fake := &fakeJetStreamPublisher{}
	pub := &jetstreamPublisher{js: fake}

	payload := []byte(`{"order_id":"abc"}`)
	if err := pub.Publish(context.Background(), "cloudbench.checkout.order-placed", payload); err != nil {
		t.Fatalf("Publish() error = %v, want nil", err)
	}
	if fake.calls != 1 {
		t.Fatalf("underlying JetStream.Publish calls = %d, want 1", fake.calls)
	}
	if fake.gotSubject != "cloudbench.checkout.order-placed" {
		t.Errorf("subject = %q, want %q", fake.gotSubject, "cloudbench.checkout.order-placed")
	}
	if string(fake.gotPayload) != string(payload) {
		t.Errorf("payload = %q, want %q", fake.gotPayload, payload)
	}
}

func TestJetstreamPublisher_Publish_PropagatesError(t *testing.T) {
	wantErr := errors.New("no responders available")
	fake := &fakeJetStreamPublisher{err: wantErr}
	pub := &jetstreamPublisher{js: fake}

	if err := pub.Publish(context.Background(), "subject", []byte("data")); !errors.Is(err, wantErr) {
		t.Fatalf("Publish() error = %v, want it to wrap %v", err, wantErr)
	}
}

// --- warm-up dial wiring (SPEC-autoscaler-readiness CAP-2) ---------------
//
// See cmd/catalog/main_test.go's equivalent for why this test exists:
// withProbes has no test anywhere else in the module and no other cmd
// test exercises mux wiring, so a swapped wrapping order would be
// invisible. Three things hold together here -- the dial slows the domain
// route, it does not slow /healthz, /readyz or /metrics, and metricsmw
// still resolves its AD-4 `route` label.

// dialTestHandlerDelay gives the inner handler a known duration: the
// dial's cost is a multiple of the pod's own EWMA of that duration.
const dialTestHandlerDelay = 10 * time.Millisecond

type slowPublisher struct{}

func (slowPublisher) Publish(context.Context, string, []byte) error {
	time.Sleep(dialTestHandlerDelay)
	return nil
}

// writeDialConfig renders the on-disk shape warmup-configmap.yaml mounts,
// with a capacity low enough that the added cost dominates the handler's
// own duration and a last point far enough out that the ramp cannot
// converge mid-test.
func writeDialConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "warmup.yaml")
	body := strings.Join([]string{
		"enabled: true",
		"cpu:",
		"  rampByTime:",
		"  - at: 0s",
		"    capacity: 0.1",
		"  - at: 1h",
		"    capacity: 1",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write warm-up config: %v", err)
	}
	return path
}

func timeRequest(h http.Handler, method, target string, body io.Reader) (time.Duration, int) {
	req := httptest.NewRequest(method, target, body)
	rec := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rec, req)
	return time.Since(start), rec.Code
}

// durationSum reads cloudbench_request_duration_seconds_sum for route out
// of the service's own /metrics output -- see cmd/catalog/main_test.go's
// copy for why this reads the histogram the way Prometheus does.
func durationSum(t *testing.T, h http.Handler, route string) float64 {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, "cloudbench_request_duration_seconds_sum{") {
			continue
		}
		if !strings.Contains(line, `route="`+route+`"`) {
			continue
		}
		fields := strings.Fields(line)
		v, err := strconv.ParseFloat(fields[len(fields)-1], 64)
		if err != nil {
			t.Fatalf("parse %q: %v", line, err)
		}
		return v
	}
	return 0
}

func post() io.Reader { return strings.NewReader(`{"product_id":"widget-1"}`) }

func TestWarmupDial_SlowsTheDomainRouteButNotTheProbes(t *testing.T) {
	const route = "POST /checkout"

	dial, err := warmup.Middleware(context.Background(), "checkout", writeDialConfig(t))
	if err != nil {
		t.Fatalf("warmup.Middleware() error = %v, want nil", err)
	}
	if len(dial) != 1 {
		t.Fatalf("warmup.Middleware() returned %d middleware, want 1", len(dial))
	}

	// Both muxes come from run()'s own composition. The undialled one is
	// the baseline every assertion below is relative to: an absolute
	// millisecond ceiling would fail under machine load rather than for
	// the wiring being wrong.
	nc := &fakeNatsPinger{connected: true}
	plain := newHandler(slowPublisher{}, nc)
	dialled := newHandler(slowPublisher{}, nc, dial...)

	// The dial's first request pays nothing -- it is the sample later
	// requests are scaled by.
	for _, h := range []http.Handler{plain, dialled} {
		if _, code := timeRequest(h, http.MethodPost, "/checkout", post()); code != http.StatusAccepted {
			t.Fatalf("warm-up request status = %d, want 202", code)
		}
	}

	undialledDomain, code := timeRequest(plain, http.MethodPost, "/checkout", post())
	if code != http.StatusAccepted {
		t.Fatalf("undialled domain request status = %d, want 202", code)
	}

	beforeSum := durationSum(t, dialled, route)
	dialledDomain, code := timeRequest(dialled, http.MethodPost, "/checkout", post())
	if code != http.StatusAccepted {
		t.Fatalf("dialled domain request status = %d, want 202 -- the dial must never change a status code", code)
	}
	afterSum := durationSum(t, dialled, route)

	extra := dialledDomain - undialledDomain
	if extra < dialTestHandlerDelay {
		t.Fatalf("the dial added %s (dialled %s vs undialled %s), want at least %s at capacity 0.1", extra, dialledDomain, undialledDomain, dialTestHandlerDelay)
	}

	// AD-25's one requirement of the placement: the dial sits inside
	// metricsmw, so its cost is measured. A dial moved outside metricsmw
	// would slow the route by exactly as much and every wall-clock
	// assertion would still pass, while the histogram recorded only the
	// inner handler.
	observed := afterSum - beforeSum
	if want := undialledDomain.Seconds() + extra.Seconds()/2; observed < want {
		t.Errorf("metricsmw observed %.4fs for the dialled request, want at least %.4fs: the dial's cost must fall inside metricsmw's measurement, not outside it", observed, want)
	}

	for _, probe := range []string{"/healthz", "/readyz", "/metrics"} {
		base, code := timeRequest(plain, http.MethodGet, probe, nil)
		if code != http.StatusOK {
			t.Errorf("undialled %s status = %d, want 200", probe, code)
		}
		got, code := timeRequest(dialled, http.MethodGet, probe, nil)
		if code != http.StatusOK {
			t.Errorf("dialled %s status = %d, want 200", probe, code)
		}
		if limit := base + extra/2; got > limit {
			t.Errorf("%s took %s on the dialled mux against %s undialled (limit %s), want it clear of the dial: probe and scrape routes must not pass through it", probe, got, base, limit)
		}
	}

	rec := httptest.NewRecorder()
	dialled.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `route="POST /checkout",service="checkout"`) {
		t.Errorf("/metrics does not carry the resolved AD-4 route label for the dialled route; a dial outside the domain mux would relabel it \"unknown\"")
	}
	if strings.Contains(body, `route="unknown"`) {
		t.Errorf("/metrics carries route=\"unknown\": metricsmw could not resolve the pattern, so the dial is wrapping the mux instead of the route")
	}
}
