package imap

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/emersion/go-imap/v2/imapclient"
)

// Bughunt: when the operation context ends while fn is running, locked
// wraps the context error with %w but the operation's own error with %v,
// so errors.Is can no longer recognise the operation's sentinel (here
// errNotFound/os.ErrNotExist, the not-found spelling checkValidity
// produces and callers rely on). Both failures must stay recognisable.
func TestLockedWrapsBothErrors(t *testing.T) {
	h := startMemServer(t)
	c := h.newTestClient(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := c.locked(ctx, func(_ context.Context, _ *imapclient.Client) error {
		// The operation determines its outcome, then the caller's
		// context ends before locked reports it.
		cancel()
		return errNotFound
	})
	if err == nil {
		t.Fatal("locked returned nil, want the context and operation errors")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("locked error = %v, want it to wrap context.Canceled", err)
	}
	if !errors.Is(err, errNotFound) {
		t.Errorf("locked error = %v, want it to wrap errNotFound (the operation's error)", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("locked error = %v, want it to wrap os.ErrNotExist", err)
	}
}
