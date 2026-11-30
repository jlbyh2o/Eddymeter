package store

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"
)

func TestWaitForRetriesUntilSuccess(t *testing.T) {
	calls := 0
	err := WaitFor(context.Background(), slog.New(slog.DiscardHandler), "test", 10*time.Second,
		func(context.Context) error {
			calls++
			if calls < 2 {
				return errors.New("not yet")
			}
			return nil
		})
	if err != nil {
		t.Fatalf("WaitFor: %v", err)
	}
	if calls != 2 {
		t.Errorf("connect called %d times, want 2", calls)
	}
}

func TestWaitForGivesUp(t *testing.T) {
	sentinel := errors.New("down")
	err := WaitFor(context.Background(), slog.New(slog.DiscardHandler), "test", 200*time.Millisecond,
		func(context.Context) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("WaitFor error = %v, want it to wrap %v", err, sentinel)
	}
}
