package msgstore

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
)

// Prefetch (pooled path) must report failure when the fetched message
// cannot be written to the cache: its contract is to make sure every ID
// is present in the cache.
func TestPrefetchStoreFailure(t *testing.T) {
	dir := t.TempDir()
	// A regular file where the messages directory must be makes every
	// cache write fail, while leaving the dir itself usable.
	if err := os.WriteFile(filepath.Join(dir, "messages"), []byte("not a dir"), 0o600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	s := New(cachedir.At(dir), newFetcher("pf1"))

	err := s.Prefetch([]email.ID{"pf1"})
	if err == nil {
		t.Fatalf("Prefetch returned nil error, but the message was not cached (isCached=%v): cache write failure reported as success", s.isCached("pf1"))
	}
	if s.isCached("pf1") {
		t.Fatalf("Prefetch returned error %v, yet the message is cached", err)
	}
}

// Prefetch (batched path) must report failure when the fetched message
// cannot be written to the cache: its contract is to make sure every ID
// is present in the cache.
func TestPrefetchBatchedStoreFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "messages"), []byte("not a dir"), 0o600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	b := &batchFetcher{fakeFetcher: newFetcher("bf1")}
	s := New(cachedir.At(dir), b)

	err := s.Prefetch([]email.ID{"bf1"})
	if err == nil {
		t.Fatalf("Prefetch (batched) returned nil error, but the message was not cached (isCached=%v): cache write failure reported as success", s.isCached("bf1"))
	}
	if s.isCached("bf1") {
		t.Fatalf("Prefetch returned error %v, yet the message is cached", err)
	}
}

// When the store batch's Close fails to append the index entries, the
// .eml files it wrote are unreachable: Prefetch must not report success.
func TestPrefetchBatchCloseFailure(t *testing.T) {
	dir := t.TempDir()
	// message_info.bin as a directory makes the batch Close fail when it
	// tries to append the buffered index entries.
	if err := os.Mkdir(filepath.Join(dir, "message_info.bin"), 0o700); err != nil {
		t.Fatalf("setup: %v", err)
	}
	s := New(cachedir.At(dir), newFetcher("pc1"))

	err := s.Prefetch([]email.ID{"pc1"})
	if err == nil {
		t.Fatalf("Prefetch returned nil error, but the message is not in the cache index (isCached=%v): batch Close failure reported as success", s.isCached("pc1"))
	}
	if s.isCached("pc1") {
		t.Fatalf("Prefetch returned error %v, yet the message is cached", err)
	}
}
