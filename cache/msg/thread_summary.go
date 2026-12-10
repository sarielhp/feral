package msg

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/dirlock"
)

// A thread summary is cached beside the per-message summaries F4
// writes (<id>.llm_summary.md under messages/YYYY/MM/DD), in their own
// directory: a thread has no message file of its own to sit beside,
// and its key -- a hash of the thread root and its sorted member IDs,
// made by the caller -- names the whole member set, so a new member
// is a new file and the old summary simply stops being read.

// threadSummaryPath is key's cached thread summary.
func threadSummaryPath(downloadDir, key string) (string, error) {
	if key == "" || strings.ContainsAny(key, "/\\") || strings.Contains(key, "..") {
		return "", fmt.Errorf("invalid thread summary key %q", key)
	}
	return filepath.Join(downloadDir, "messages", "thread_summaries", key+".llm_summary.md"), nil
}

// ReadThreadSummary returns the cached thread summary for key, or an
// error when none is cached.
func ReadThreadSummary(account cachedir.Account, key string) (string, error) {
	p, err := threadSummaryPath(account.Path(), key)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// StoreThreadSummary writes key's thread summary into the cache,
// creating the directory if needed.
func StoreThreadSummary(account cachedir.Account, key, summary string) error {
	p, err := threadSummaryPath(account.Path(), key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	return dirlock.AtomicWrite(p, []byte(summary), 0600)
}
