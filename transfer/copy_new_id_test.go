package transfer

import (
	"bytes"
	"fmt"
	"slices"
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

// mintingCopyClient is a same-account client whose copies are new
// messages with IDs of their own, as Outlook's are (mailclient.CopyIndexer):
// copying m1 into a folder puts copy1 there, and m1 is not in that folder.
type mintingCopyClient struct {
	*mailclient.MockMailClient
	server map[string][]email.ID
	minted int
}

func (c *mintingCopyClient) IndexesCopies() {}

func (c *mintingCopyClient) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	return append([]email.ID(nil), c.server[strings.ToLower(folder.String())]...), nil
}

func (c *mintingCopyClient) CopyEmail(ids []email.ID, _, dest label.Folder) error {
	for _, id := range ids {
		raw, err := msg.Read(c.Cfg.AccountCache, id)
		if err != nil {
			return err
		}
		c.minted++
		copyID := email.ID(fmt.Sprintf("copy%d", c.minted))
		if err := msg.Store(c.Cfg.AccountCache, copyID, raw, time.Now()); err != nil {
			return err
		}
		key := strings.ToLower(dest.String())
		c.server[key] = append(c.server[key], copyID)
	}
	return nil
}

// A copy that mints a new destination ID must not be recorded (in the
// Result, the destination index or the journal) under the source ID: that
// ID is not in the destination folder on this backend. Reporting no
// destination ID -- and confirming by listing the folder, as a move does
// when an upload returns no ID -- is the honest record.
func TestCopyNewID(t *testing.T) {
	acct := cachedir.At(t.TempDir())
	client := &mintingCopyClient{
		MockMailClient: &mailclient.MockMailClient{
			BackendTypeVal: "outlook",
			Cfg:            &cfg_g.Config{SelectedAccount: "same", AccountCache: acct},
		},
		server: map[string][]email.ID{},
	}

	const raw = "Message-ID: <m1@example.com>\nDate: Wed, 02 Sep 2026 10:00:00 +0000\nFrom: a@example.com\nSubject: one\n\nbody"
	if err := msg.Store(acct, "m1", []byte(raw), time.Now()); err != nil {
		t.Fatal(err)
	}
	client.server["inbox"] = []email.ID{"m1"}

	var removed []email.ID
	remove := func(_ label.Folder, msgs []Removal) ([]email.ID, error) {
		for _, rm := range msgs {
			removed = append(removed, rm.ID)
		}
		return nil, nil
	}
	m, err := NewMover(client, client, label.FromServer("INBOX"), Options{Remove: remove})
	if err != nil {
		t.Fatal(err)
	}
	it := Item{
		ID:     "m1",
		Parsed: email.ParseReader(bytes.NewReader([]byte(raw)), "m1", ""),
		Raw:    []byte(raw),
		Dest:   label.FromServer("Archive"),
	}
	res := m.Move(it)
	if !res.OK() {
		t.Fatalf("Move = %+v; want success: the copy landed in the destination", res)
	}
	if len(removed) != 1 {
		t.Fatalf("removals = %v; want the source removed once the copy is confirmed", removed)
	}
	held := client.server["archive"]
	if res.DestID != "" && !slices.Contains(held, res.DestID) {
		t.Fatalf("DestID = %q, but the destination folder holds %v; the source ID must not be recorded as the destination ID on a backend whose copies get new IDs", res.DestID, held)
	}
}
