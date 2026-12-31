package msgstore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/email"
)

// lockProbe reads a folder index from another goroutine while a download is
// in flight, as the TUI does when a folder is opened.
type lockProbe struct {
	*fakeFetcher
	dir     cachedir.Account
	blocked chan struct{}
}

func (p *lockProbe) FetchRaw(ctx context.Context, id email.ID) ([]byte, error) {
	done := make(chan struct{})
	go func() {
		_, _ = folderindex.IDs(p.dir, "INBOX")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		select {
		case p.blocked <- struct{}{}:
		default:
		}
	}
	return p.fakeFetcher.FetchRaw(ctx, id)
}

type batchLockProbe struct{ *lockProbe }

func (p batchLockProbe) FetchRawBatch(ctx context.Context, ids []email.ID, yield func(email.ID, []byte) error) error {
	for _, id := range ids {
		raw, err := p.FetchRaw(ctx, id)
		if err != nil {
			return err
		}
		if err := yield(id, raw); err != nil {
			return err
		}
	}
	return nil
}

// A download held the account's cache lock while the server answered.
func TestDownloadLeavesTheCacheReadable(t *testing.T) {
	for _, batched := range []bool{false, true} {
		t.Run(fmt.Sprintf("batched=%v", batched), func(t *testing.T) {
			dir := cachedir.At(t.TempDir())
			if err := folderindex.Add(dir, "INBOX", "old"); err != nil {
				t.Fatal(err)
			}
			probe := &lockProbe{fakeFetcher: newFetcher("a", "b"), dir: dir, blocked: make(chan struct{}, 1)}
			var fetch RawFetcher = probe
			if batched {
				fetch = batchLockProbe{probe}
			}
			s := New(dir, fetch)
			s.Workers = 1
			if err := s.Prefetch([]email.ID{"a", "b"}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-probe.blocked:
				t.Error("a folder could not be read while a message was downloading")
			default:
			}
			if !s.isCached("a") || !s.isCached("b") {
				t.Error("a downloaded message is not in the cache")
			}
		})
	}
}

// More messages than one group holds all arrive, each group as it fills.
func TestPrefetchWritesInGroups(t *testing.T) {
	var names []string
	var ids []email.ID
	for i := range 2*maxHeldMessages + 3 {
		names = append(names, fmt.Sprintf("g%d", i))
		ids = append(ids, email.ID(names[i]))
	}
	s := New(cachedir.At(t.TempDir()), newFetcher(names...))
	if err := s.Prefetch(ids); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if !s.isCached(id) {
			t.Fatalf("%s is not cached", id)
		}
	}
}
