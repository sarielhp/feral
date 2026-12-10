package transfer

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// caseFolderClient is a destination whose folders are named
// case-insensitively, as on every backend feral supports (see the model
// server in mailclient's cache model test): "Archive" and "archive" are
// one server folder. It lists what the server holds and stores uploads.
type caseFolderClient struct {
	*mailclient.MockMailClient
	server  map[string][]email.ID
	uploads int
}

func (c *caseFolderClient) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	return append([]email.ID(nil), c.server[strings.ToLower(folder.String())]...), nil
}

func (c *caseFolderClient) UploadRawEmail(raw []byte, target label.Folder) (email.ID, error) {
	c.uploads++
	id := email.ID(fmt.Sprintf("up%d", c.uploads))
	if err := msg.Store(c.Cfg.AccountCache, id, raw, time.Now()); err != nil {
		return "", err
	}
	key := strings.ToLower(target.String())
	c.server[key] = append(c.server[key], id)
	return id, nil
}

// The destination folder index is per folder, and two spellings of one
// folder are one folder (they are one index file on disk), so an upload
// recorded through one spelling must be visible through the other within
// the same run. Otherwise the second spelling's stale index re-uploads a
// message the server already holds in that folder.
func TestFolderCase(t *testing.T) {
	acct := cachedir.At(t.TempDir())
	srcAcct := cachedir.At(t.TempDir())
	src := &mailclient.MockMailClient{
		BackendTypeVal: "mbox",
		Cfg:            &cfg_g.Config{SelectedAccount: "src", AccountCache: srcAcct},
	}
	dst := &caseFolderClient{
		MockMailClient: &mailclient.MockMailClient{
			BackendTypeVal: "gmail",
			Cfg:            &cfg_g.Config{SelectedAccount: "dst", AccountCache: acct},
		},
		server: map[string][]email.ID{},
	}

	raw := func(msgID, subject string) []byte {
		return []byte(fmt.Sprintf("Message-ID: <%s>\nDate: Wed, 02 Sep 2026 10:00:00 +0000\nFrom: a@example.com\nSubject: %s\n\nbody", msgID, subject))
	}
	item := func(id, msgID, subject string) Item {
		r := raw(msgID, subject)
		return Item{ID: email.ID(id), Parsed: email.ParseReader(bytes.NewReader(r), email.ID(id), ""), Raw: r}
	}

	// The server folder already holds Y under a destination ID.
	if err := msg.Store(acct, "ydest", raw("y@example.com", "why"), time.Now()); err != nil {
		t.Fatal(err)
	}
	dst.server["archive"] = []email.ID{"ydest"}

	m, err := NewMover(src, dst, label.FromServer("INBOX"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	upper := label.FromServer("Archive")
	lower := label.FromServer("archive")

	x := item("x", "x@example.com", "ex")
	x.Dest = upper
	if res := m.Copy(x); !res.OK() || res.Existed {
		t.Fatalf("Copy X to Archive = %+v; want a fresh upload", res)
	}
	y := item("y", "y@example.com", "why")
	y.Dest = lower
	if res := m.Copy(y); !res.OK() || !res.Existed {
		t.Fatalf("Copy Y to archive = %+v; want a dedup hit on the server folder", res)
	}
	z := item("z", "z@example.com", "zee")
	z.Dest = lower
	if res := m.Copy(z); !res.OK() || res.Existed {
		t.Fatalf("Copy Z to archive = %+v; want a fresh upload", res)
	}
	z.Dest = upper
	if res := m.Copy(z); !res.OK() || !res.Existed {
		t.Fatalf("Copy Z to Archive = %+v; want a dedup hit: the same server folder, uploaded a moment ago", res)
	}
	if dst.uploads != 2 {
		t.Fatalf("uploads = %d; want 2 (X and Z once each), the server folder must not hold Z twice", dst.uploads)
	}
}
