package msgstore

import (
	"errors"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
)

// A batch fetch that fails for a whole chunk loses every message in the
// chunk; the summary error must say so ("3 of 3"), not count the single
// aggregated chunk error as one message.
func TestPrefetchBatchFailureCount(t *testing.T) {
	f := newFetcher("bc1", "bc2", "bc3")
	f.err = errRemote
	b := &batchFetcher{fakeFetcher: f}
	s := New(cachedir.At(t.TempDir()), b)

	err := s.Prefetch([]email.ID{"bc1", "bc2", "bc3"})
	if err == nil {
		t.Fatal("Prefetch returned nil despite the batch fetch failing for every message")
	}
	if !errors.Is(err, errRemote) {
		t.Errorf("Prefetch error = %v, want it to wrap %v", err, errRemote)
	}
	if !strings.Contains(err.Error(), "3 of 3") {
		t.Errorf("Prefetch error = %q, want it to report 3 of 3 messages could not be retrieved", err)
	}
}
