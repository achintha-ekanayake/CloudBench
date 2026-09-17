package checkout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakePublisher is an in-memory Publisher fake, per this package's doc
// comment: no live NATS/JetStream broker needed to test the publish logic.
type fakePublisher struct {
	subject string
	payload []byte
	err     error
	calls   int
}

func (p *fakePublisher) Publish(_ context.Context, subject string, data []byte) error {
	p.calls++
	p.subject = subject
	p.payload = data
	return p.err
}

func TestHandlePost_PublishesOrderPlacedEvent(t *testing.T) {
	pub := &fakePublisher{}
	handler := NewHandler(pub)

	body := bytes.NewBufferString(`{"product_id":"widget-1"}`)
	req := httptest.NewRequest(http.MethodPost, "/checkout", body)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusAccepted, rec.Body.String())
	}
	if pub.calls != 1 {
		t.Fatalf("publisher.calls = %d, want 1", pub.calls)
	}
	if pub.subject != SubjectOrderPlaced {
		t.Errorf("published subject = %q, want %q", pub.subject, SubjectOrderPlaced)
	}

	var event OrderPlacedEvent
	if err := json.Unmarshal(pub.payload, &event); err != nil {
		t.Fatalf("unmarshal published payload: %v", err)
	}
	if event.ProductID != "widget-1" {
		t.Errorf("event.ProductID = %q, want %q", event.ProductID, "widget-1")
	}
	if event.OrderID == "" {
		t.Error("event.OrderID is empty, want a generated id")
	}

	var resp checkoutResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.OrderID != event.OrderID {
		t.Errorf("response order_id = %q, want it to match the published event's %q", resp.OrderID, event.OrderID)
	}
	if resp.Status != "accepted" {
		t.Errorf("response status = %q, want %q", resp.Status, "accepted")
	}
}

func TestHandlePost_GeneratesDistinctOrderIDsPerRequest(t *testing.T) {
	pub := &fakePublisher{}
	handler := NewHandler(pub)

	post := func() string {
		req := httptest.NewRequest(http.MethodPost, "/checkout", bytes.NewBufferString(`{}`))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var resp checkoutResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		return resp.OrderID
	}

	first := post()
	second := post()
	if first == "" || second == "" {
		t.Fatal("expected non-empty order ids")
	}
	if first == second {
		t.Errorf("two requests generated the same order id %q, want distinct ids", first)
	}
}

func TestHandlePost_PublishFailureReturns500(t *testing.T) {
	pub := &fakePublisher{err: errors.New("nats: no responders")}
	handler := NewHandler(pub)

	req := httptest.NewRequest(http.MethodPost, "/checkout", bytes.NewBufferString(`{"product_id":"widget-1"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandlePost_EmptyBodyAccepted(t *testing.T) {
	pub := &fakePublisher{}
	handler := NewHandler(pub)

	req := httptest.NewRequest(http.MethodPost, "/checkout", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusAccepted)
	}
}

func TestHandlePost_MalformedBodyStillAccepted(t *testing.T) {
	pub := &fakePublisher{}
	handler := NewHandler(pub)

	req := httptest.NewRequest(http.MethodPost, "/checkout", bytes.NewBufferString(`not json`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d (a malformed body is tolerated, not fatal)", rec.Code, http.StatusAccepted)
	}

	var event OrderPlacedEvent
	if err := json.Unmarshal(pub.payload, &event); err != nil {
		t.Fatalf("unmarshal published payload: %v", err)
	}
	if event.ProductID != "" {
		t.Errorf("event.ProductID = %q, want empty for a malformed body", event.ProductID)
	}
}

func TestHandlePost_OversizedBodyDoesNotCrash(t *testing.T) {
	pub := &fakePublisher{}
	handler := NewHandler(pub)

	oversized := bytes.Repeat([]byte("a"), maxRequestBodyBytes*2)
	req := httptest.NewRequest(http.MethodPost, "/checkout", bytes.NewReader(oversized))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// maxRequestBodyBytes only bounds how much is read -- an oversized body
	// still fails to decode as valid JSON and is tolerated the same way a
	// malformed one is (still publishes, still 202), it just must not hang
	// or crash reading an unbounded body.
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusAccepted)
	}
	if pub.calls != 1 {
		t.Fatalf("publisher.calls = %d, want 1", pub.calls)
	}
}
