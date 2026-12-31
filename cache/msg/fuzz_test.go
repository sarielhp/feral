package msg

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/message_info"
)

// fuzzIDIsFileSafe keeps a fuzzed ID usable as one file name inside the
// cache directory: a separator or NUL would name a path outside the
// t.TempDir() the test owns. Cache IDs are backend-assigned file names,
// never paths, so such inputs are out of contract for Store.
func fuzzIDIsFileSafe(id string) bool {
	return !strings.ContainsRune(id, '/') && !strings.ContainsRune(id, '\\') && !strings.ContainsRune(id, '\x00')
}

func fuzzWriteSummaryFiles(dir, id string, summary []byte) bool {
	rels := []string{
		filepath.Join("messages", "0000", "00", "00", id+".summary.json"),
		filepath.Join("messages", "0000", "00", "00", id+".llm_summary.md"),
		filepath.Join("messages", "2026", "12", "30", id+".summary.json"),
		filepath.Join("messages", "2026", "12", "30", id+".llm_summary.md"),
		id + ".summary.json",
	}
	for _, rel := range rels {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return false
		}
		if err := os.WriteFile(p, summary, 0600); err != nil {
			return false
		}
	}
	return true
}

// FuzzMsgStoreReadAndRepair stores a fuzzed body under a fuzzed ID: a
// successful Store must round-trip through Exists and Read byte for byte,
// and Repair in either mode must not panic.
func FuzzMsgStoreReadAndRepair(f *testing.F) {
	f.Add("m1", []byte("From: a@example.com\r\n\r\nhello\r\n"))
	f.Add("AAMkExample123", []byte("Subject: hi\r\n\r\nbody"))
	f.Add("", []byte{})
	f.Add("m1", []byte{})
	f.Add("bad\x00id", []byte("x"))
	f.Add("id/with/slash", []byte("x"))
	f.Add("日本-1", []byte("hello"))
	f.Fuzz(func(t *testing.T, id string, raw []byte) {
		if !fuzzIDIsFileSafe(id) {
			return
		}
		dir := t.TempDir()
		acct := cachedir.At(dir)
		eid := email.ID(id)
		received := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		if err := Store(acct, eid, raw, received); err == nil {
			exists, existsErr := Exists(acct, eid)
			if existsErr != nil || !exists {
				t.Fatalf("after Store: Exists = %v, %v; want true, nil", exists, existsErr)
			}
			got, readErr := Read(acct, eid)
			if readErr != nil {
				t.Fatalf("after Store: Read failed: %v", readErr)
			}
			if !bytes.Equal(got, raw) {
				t.Fatalf("Read round-trip mismatch: got %d bytes, want %d", len(got), len(raw))
			}
		}
		_, _ = Repair(acct, false)
		_, _ = Repair(acct, true)
	})
}

// FuzzMsgCorruptIndex lays fuzzed bytes over the message index
// (message_info.bin, see binPath) and the summaries Store and the readers
// keep beside each body, then reads through every path that trusts them:
// GetInfo, ReadSummary, CachedEmail and Repair must not panic.
func FuzzMsgCorruptIndex(f *testing.F) {
	var seed bytes.Buffer
	_ = message_info.WriteOne(&seed, "m1", message_info.Compact{Date: 20261230})
	_ = message_info.WriteOne(&seed, "m2", message_info.Compact{Date: 20261230})
	f.Add("m1", seed.Bytes(), []byte(`{"subject":"hi"}`))
	f.Add("m1", []byte("not a message_info index"), []byte("summary"))
	f.Add("m1", []byte{}, []byte{})
	f.Add("", []byte{0xff, 0xff}, []byte("x"))
	f.Add("bad/id", []byte("x"), []byte("y"))
	f.Add("m2", []byte{3, 0xff}, []byte{0, 1, 2})
	f.Fuzz(func(t *testing.T, id string, indexBytes []byte, summaryBytes []byte) {
		if !fuzzIDIsFileSafe(id) {
			return
		}
		dir := t.TempDir()
		acct := cachedir.At(dir)
		if err := os.WriteFile(binPath(dir), indexBytes, 0600); err != nil {
			return
		}
		if !fuzzWriteSummaryFiles(dir, id, summaryBytes) {
			return
		}
		eid := email.ID(id)
		_, _ = GetInfo(acct, eid)
		_, _ = ReadSummary(acct, eid)
		_, _ = CachedEmail(acct, eid)
		_, _ = Repair(acct, false)
	})
}
