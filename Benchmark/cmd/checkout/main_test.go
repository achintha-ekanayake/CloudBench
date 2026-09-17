package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nats-io/nats.go/jetstream"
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
