package transfer

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// A destination listing that fails gives an empty index for that lookup
// (the caller uploads rather than wrongly skipping), but that empty index
// must not be cached as the folder's index for the rest of the run: once
// listing works again, a message the server already holds in the folder
// must be found, not uploaded a second time.
func TestFailedListing(t *testing.T) {
	src := &mailclient.MockMailClient{
		BackendTypeVal: "mbox",
		Cfg:            &cfg_g.Config{SelectedAccount: "src", AccountCache: cachedir.At(t.TempDir())},
	}
	dstAcct := cachedir.At(t.TempDir())
	dst := &mailclient.MockMailClient{
		BackendTypeVal: "gmail",
		Cfg:            &cfg_g.Config{SelectedAccount: "dst", AccountCache: dstAcct},
	}

	raw := func(msgID, subject string) []byte {
		return []byte(fmt.Sprintf("Message-ID: <%s>\nDate: Wed, 02 Sep 2026 10:00:00 +0000\nFrom: a@example.com\nSubject: %s\n\nbody", msgID, subject))
	}
	item := func(id, msgID, subject string) Item {
		r := raw(msgID, subject)
		return Item{ID: email.ID(id), Parsed: email.ParseReader(bytes.NewReader(r), email.ID(id), ""), Raw: r, Dest: label.FromServer("Archive")}
	}

	// The destination folder already holds Y.
	if err := msg.Store(dstAcct, "ydest", raw("y@example.com", "why"), time.Now()); err != nil {
		t.Fatal(err)
	}
	dst.DownloadedIDs = map[string][]email.ID{"Archive": {"ydest"}}

	m, err := NewMover(src, dst, label.FromServer("INBOX"), Options{})
	if err != nil {
		t.Fatal(err)
	}

	// The first listing of the destination fails transiently.
	dst.FailOn = map[string]error{"FetchAndDownloadEmails": errors.New("transient listing failure")}
	x := item("x", "x@example.com", "ex")
	if res := m.Copy(x); !res.OK() {
		t.Fatalf("Copy X during the listing failure = %+v; want an upload (fail-open for this lookup)", res)
	}
	if len(dst.UploadedEmails) != 1 {
		t.Fatalf("uploads after X = %d; want 1", len(dst.UploadedEmails))
	}

	// Listing works again. Y is already on the server in this folder, so
	// copying it must be a dedup hit, not a second upload.
	delete(dst.FailOn, "FetchAndDownloadEmails")
	y := item("y", "y@example.com", "why")
	if res := m.Copy(y); !res.OK() || !res.Existed {
		t.Fatalf("Copy Y after listing recovered = %+v; want a dedup hit on the message the server already holds", res)
	}
	if len(dst.UploadedEmails) != 1 {
		t.Fatalf("uploads = %d; want 1: Y was re-uploaded because the failed listing was cached as the folder index", len(dst.UploadedEmails))
	}
}
