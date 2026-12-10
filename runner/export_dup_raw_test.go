package runner

import (
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// A thread member whose raw bytes can be read from neither the cache nor
// the server must not be exported at all: resolveExportItems used to fall
// back to the target message's bytes, so the export contained the target
// message again under the unreadable member's ID, subject and date.
func TestResolveExportItemsSkipsUnreadableMember(t *testing.T) {
	targetRaw := []byte("From: Alice <alice@example.com>\r\nSubject: Root\r\n\r\nroot body\r\n")
	target := &email.Email{ID: "target1", Subject: "Root", FromRaw: "Alice <alice@example.com>", EmailDate: time.Date(2026, 9, 20, 10, 0, 0, 0, time.UTC)}
	other := &email.Email{ID: "other1", Subject: "Reply", FromRaw: "Bob <bob@example.com>", EmailDate: time.Date(2026, 9, 20, 11, 0, 0, 0, time.UTC)}

	client := &mailclient.MockMailClient{Cfg: &cfg_g.Config{}}
	items := resolveExportItems(cachedir.At(t.TempDir()), client, "target1", targetRaw, []*email.Email{target, other})

	for _, item := range items {
		if item.ID == "other1" && string(item.Raw) == string(targetRaw) {
			t.Fatalf("unreadable thread member other1 was exported with the target message's bytes: %+v", items)
		}
	}
	if len(items) != 1 || items[0].ID != "target1" {
		t.Fatalf("items = %+v, want only the readable target message", items)
	}
}
