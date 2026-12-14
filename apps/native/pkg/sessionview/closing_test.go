package sessionview

import (
	"context"
	"errors"
	"testing"

	droid "github.com/kkkk2323/droid-sdk-go"
)

var sessionClosing = &droid.RPCError{Code: sessionClosingCode, Message: "The session is closing"}

func TestLoadRetriesWhileTheSessionIsClosing(t *testing.T) {
	calls := 0
	err := loadRetryingClose(context.Background(), func() error {
		calls++
		if calls < 3 {
			return sessionClosing
		}
		return nil
	})
	if err != nil {
		t.Fatalf("load error = %v, want nil", err)
	}
	if calls != 3 {
		t.Fatalf("load calls = %d, want 3", calls)
	}
}

func TestLoadDoesNotRetryAnotherError(t *testing.T) {
	for name, loadErr := range map[string]error{
		"other conflict": &droid.RPCError{Code: -32006, Message: "a different conflict"},
		"not found":      &droid.RPCError{Code: -32004, Message: "The session is closing"},
		"plain error":    errors.New("The session is closing"),
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			err := loadRetryingClose(context.Background(), func() error {
				calls++
				return loadErr
			})
			if !errors.Is(err, loadErr) {
				t.Fatalf("load error = %v, want %v", err, loadErr)
			}
			if calls != 1 {
				t.Fatalf("load calls = %d, want 1", calls)
			}
		})
	}
}

func TestLoadRetryingCloseStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	err := loadRetryingClose(ctx, func() error {
		calls++
		cancel()
		return sessionClosing
	})
	if !errors.Is(err, sessionClosing) {
		t.Fatalf("load error = %v, want %v", err, sessionClosing)
	}
	if calls != 1 {
		t.Fatalf("load calls = %d, want 1", calls)
	}
}
