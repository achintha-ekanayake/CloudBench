package startup

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRetry_SucceedsOnFirstAttempt(t *testing.T) {
	calls := 0
	err := Retry(context.Background(), "test", func(context.Context) error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatalf("Retry() error = %v, want nil", err)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestRetry_RetriesUntilSuccess(t *testing.T) {
	calls := 0
	err := Retry(context.Background(), "test", func(context.Context) error {
		calls++
		if calls < 3 {
			return errors.New("not ready yet")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Retry() error = %v, want nil", err)
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
}

func TestRetry_GivesUpAfterParentCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled: the very first attempt's ctx.Done() fires immediately.

	calls := 0
	err := Retry(ctx, "test", func(context.Context) error {
		calls++
		return errors.New("still not ready")
	})
	if err == nil {
		t.Fatal("Retry() error = nil, want an error once the budget is exhausted")
	}
}

func TestRetry_OneSlowStepDoesNotStarveAnother(t *testing.T) {
	// Each Retry call gets its own fresh StepTimeout-bounded budget derived
	// from the parent, not a shared deadline -- so a first step that
	// consumes most of a hypothetical shared budget must not prevent a
	// second, independent Retry call from getting its own full chance.
	parent := context.Background()

	firstCalls := 0
	_ = Retry(parent, "first", func(context.Context) error {
		firstCalls++
		if firstCalls < 2 {
			return errors.New("slow")
		}
		return nil
	})

	secondCalls := 0
	start := time.Now()
	err := Retry(parent, "second", func(context.Context) error {
		secondCalls++
		return nil
	})
	if err != nil {
		t.Fatalf("second Retry() error = %v, want nil", err)
	}
	if secondCalls != 1 {
		t.Errorf("second step calls = %d, want 1 (its own fresh budget, unaffected by the first step)", secondCalls)
	}
	if elapsed := time.Since(start); elapsed > RetryInterval {
		t.Errorf("second Retry() took %v, want it to succeed immediately on a fresh budget", elapsed)
	}
}
