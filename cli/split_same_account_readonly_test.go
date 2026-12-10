package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// A cross-account split out of a read-only source refuses before
// uploading anything (transfer.RefuseReadOnlySource, exercised by
// TestExecuteSplitMoveRefusesReadOnlySourceCrossAccount). The
// same-account branch of executeSplitMove must be honest the same way:
// the read-only decorator only simulates the MoveEmail, it returns nil,
// so the command must not report "Successfully moved/removed ..." for a
// move that never happened.
func TestExecuteSplitMoveSameAccountReadOnlyReportsWouldMove(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	raw := []byte("From: Sender <s@example.com>\nSubject: Invoice\nMessage-ID: <m1@example.com>\n\nbody\n")
	if err := msg.Store(cachedir.At(srcDir), email.ID("m1"), raw, time.Now()); err != nil {
		t.Fatalf("msg.Store: %v", err)
	}

	srcCfg := &cfg_g.Config{ReadOnly: true, SelectedAccount: "src", AccountCache: cachedir.At(srcDir), Paths: cfg_g.Paths{CacheRoot: root}}
	srcMock := &mailclient.MockMailClient{Cfg: srcCfg, Labels: []string{"INBOX", "Receipts"}}
	// The production stack for a read-only account: Checking(ReadOnly(backend)).
	src := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(srcMock, "src"), "src", &cache.NoOpCacheStore{})

	var out, errBuf bytes.Buffer
	// No global --read-only/--dry-run: only the account refuses.
	session := &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: root}}, Out: &out, Err: &errBuf}

	err := executeSplitMove(session, src, src, []email.ID{"m1"},
		label.FromServer("INBOX"), label.FromServer("Receipts"), cachedir.At(srcDir), "src:INBOX", "src:Receipts")
	if strings.Contains(errBuf.String(), "Successfully moved/removed") {
		t.Errorf("same-account split on a read-only account claimed success for a simulated move (err=%v):\n%s", err, errBuf.String())
	}
	if err == nil && !strings.Contains(strings.ToLower(errBuf.String()), "would") {
		t.Errorf("same-account split on a read-only account neither refused nor reported what it would do (err=%v):\n%s", err, errBuf.String())
	}
	if len(srcMock.MovedEmails) != 0 {
		// The decorator must have kept the backend untouched; reaching
		// this means the claim above was about a real (mock) move, not
		// a simulated one, and the test setup is wrong.
		t.Fatalf("setup: backend MoveEmail was reached %d time(s)", len(srcMock.MovedEmails))
	}
}
