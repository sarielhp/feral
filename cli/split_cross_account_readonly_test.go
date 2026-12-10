package cli

import (
	"bytes"
	"path/filepath"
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

// A cross-account split out of a read-only source account must refuse before
// uploading anything, exactly as the cross-account splice does
// (mailclient.Refuses on the source). Uploading first and then only
// simulating the removal from the source leaves a duplicate on the
// destination and reports a move that never completed.
func TestExecuteSplitMoveRefusesReadOnlySourceCrossAccount(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	dstDir := filepath.Join(root, "dst")

	raw := []byte("From: Sender <s@example.com>\nSubject: Invoice\nMessage-ID: <m1@example.com>\n\nbody\n")
	if err := msg.Store(cachedir.At(srcDir), email.ID("m1"), raw, time.Now()); err != nil {
		t.Fatalf("msg.Store: %v", err)
	}

	srcCfg := &cfg_g.Config{ReadOnly: true, SelectedAccount: "src", AccountCache: cachedir.At(srcDir), Paths: cfg_g.Paths{CacheRoot: root}}
	dstCfg := &cfg_g.Config{SelectedAccount: "dst", AccountCache: cachedir.At(dstDir), Paths: cfg_g.Paths{CacheRoot: root}}
	srcMock := &mailclient.MockMailClient{Cfg: srcCfg, Labels: []string{"INBOX", "Trash"}}
	dstMock := &mailclient.MockMailClient{Cfg: dstCfg}
	src := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(srcMock, "src"), "src", &cache.NoOpCacheStore{})
	dst := mailclient.NewCheckingMailClient(dstMock, "dst", &cache.NoOpCacheStore{})

	var out, errBuf bytes.Buffer
	session := &Session{Config: &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: root}}, Out: &out, Err: &errBuf}

	err := executeSplitMove(session, src, dst, []email.ID{"m1"},
		label.FromServer("INBOX"), label.FromServer("Receipts"), cachedir.At(srcDir), "src:INBOX", "dst:Receipts")
	if err == nil {
		t.Fatalf("executeSplitMove from a read-only source: err = nil, want a refusal before any upload (destination uploads=%v)", dstMock.UploadedEmails)
	}
	if len(dstMock.UploadedEmails) != 0 {
		t.Errorf("uploaded %d message(s) to the destination before the simulated source removal", len(dstMock.UploadedEmails))
	}
}
