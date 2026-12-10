package imap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
)

// A dial that fails because the operation context's deadline passed
// must surface context.DeadlineExceeded. locked preserves the context
// sentinel when an operation is cut short (it wraps both the context
// error and the operation's error -- see locked_wrap_test), and
// ensureConn's LOGIN branch does the same by returning ctx.Err() when
// the context ended during login. The DIAL branch does neither: it
// wraps only the dial error, and locked returns ensureConn's error
// directly, bypassing its context check. The production dial sets its
// Dialer timeout from the context deadline and takes no context
// itself, so on expiry it returns an i/o timeout
// (os.ErrDeadlineExceeded) -- never context.DeadlineExceeded -- and a
// caller checking the context sentinel (the locked_wrap contract)
// misses a deadline that is exactly what happened. The fake dial
// below reproduces that production shape: it returns when the context
// ends, with the i/o-timeout error a timed-out Dialer gives.
func TestDialDeadlineSurfacesContextError(t *testing.T) {
	h := startMemServer(t)
	c := h.newTestClient(t)
	id, err := mintID("INBOX", 1, 1)
	if err != nil {
		t.Fatal(err)
	}

	original := dial
	dial = func(ctx context.Context, addr string) (*imapclient.Client, error) {
		<-ctx.Done()
		return nil, fmt.Errorf("dial tcp %s: i/o timeout: %w", addr, os.ErrDeadlineExceeded)
	}
	t.Cleanup(func() { dial = original })

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err = c.GetRawMessageContext(ctx, id)
	if err == nil {
		t.Fatal("GetRawMessageContext with a dial cut short by the deadline returned nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("GetRawMessageContext error = %v, want it to wrap context.DeadlineExceeded (the dial timed out because the deadline passed)", err)
	}
}
