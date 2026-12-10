package contacts

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
)

// A damaged suggested_contacts.json must stop the recording, never load as
// empty and be overwritten with just the new recipient: the damaged bytes are
// the only copy of the history recorded so far and must be left for repair.
func TestSentDamagedHistory(t *testing.T) {
	dir := t.TempDir()
	cfg := &cfg_g.Config{
		Paths: cfg_g.Paths{
			CacheRoot: filepath.Join(dir, "cache"),
		},
	}

	path := DefaultHistoryPath(cfg)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	damaged := []byte(`{"updated":"2026-01-01T00:00:00Z","entries":[{"id":"harvest:alice@example.com","name":"Alice","emails":["alice@example.com"],"frequency":3}` + "\n")
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadHistory(path); err == nil {
		t.Fatal("test setup: damaged history unexpectedly loads")
	}

	RecordSentRecipients(cfg, []byte("To: Bob <bob@example.com>\r\n\r\nhello\r\n"))

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(damaged) {
		t.Fatalf("damaged history was overwritten instead of left untouched:\n got: %s\nwant: %s", got, damaged)
	}
}

// A damaged suggested_contacts.json must stop the recording, never load as
// empty and be overwritten with just the archived sender: the damaged bytes
// are the only copy of the history recorded so far and must be left for repair.
func TestArchivedDamagedHistory(t *testing.T) {
	dir := t.TempDir()
	cfg := &cfg_g.Config{
		Paths: cfg_g.Paths{
			CacheRoot: filepath.Join(dir, "cache"),
		},
	}

	acct := cachedir.At(filepath.Join(dir, "acct"))
	raw := []byte("From: Alice <alice@example.com>\r\nSubject: hello\r\n\r\nbody\r\n")
	if err := msg.Store(acct, email.ID("m1"), raw, time.Now()); err != nil {
		t.Fatal(err)
	}

	path := DefaultHistoryPath(cfg)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	damaged := []byte(`{"updated":"2026-01-01T00:00:00Z","entries":[{"id":"harvest:carol@example.com","name":"Carol","emails":["carol@example.com"],"frequency":2}` + "\n")
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadHistory(path); err == nil {
		t.Fatal("test setup: damaged history unexpectedly loads")
	}

	RecordArchivedSender(cfg, acct, email.ID("m1"))

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(damaged) {
		t.Fatalf("damaged history was overwritten instead of left untouched:\n got: %s\nwant: %s", got, damaged)
	}
}
