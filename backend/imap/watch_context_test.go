package imap

import (
	"context"
	"sync/atomic"
	"testing"
)

// Stopping the watcher and then cancelling the context -- what every
// locked operation does on success -- must never close the connection.
// The watcher used to be left running after stop, so when it was
// scheduled late it saw both channels ready and closed a healthy
// connection about half the time; the next command failed with EOF.
func TestWatchContextStopThenCancelNeverCloses(t *testing.T) {
	var closes atomic.Int32
	closeConn := func() error {
		closes.Add(1)
		return nil
	}
	for range 20000 {
		ctx, cancel := context.WithCancel(context.Background())
		stop := watchContext(ctx, closeConn)
		stop()
		cancel()
	}
	if n := closes.Load(); n != 0 {
		t.Fatalf("connection closed %d times after a stopped watch", n)
	}
}

// A context that ends while the operation runs still closes the
// connection: that is what unblocks a go-imap Wait.
func TestWatchContextClosesOnCancel(_ *testing.T) {
	closed := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	stop := watchContext(ctx, func() error {
		close(closed)
		return nil
	})
	cancel()
	<-closed
	stop()
}
