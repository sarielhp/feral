package runner

import (
	"context"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/followup"
	"github.com/sarielhp/feral/outlookids"
)

// The Outlook ID migration rebuilds the account cache under immutable IDs
// and renames every ID-keyed store with it, so a follow-up reminder's
// message ID -- recorded in followups.json in the download directory --
// must be renamed too. An entry left holding the old default ID names a
// message the migrated cache no longer has under that ID.
func TestOutlookIDMigrationRenamesFollowupEntry(t *testing.T) {
	root := t.TempDir()
	acct := cachedir.ForAccount(root, "work")
	raw := "Message-ID: <mine-1@example.com>\r\nDate: Fri, 20 Nov 2026 08:00:00 +0000\r\n" +
		"From: Me <me@example.com>\r\nTo: other@example.com\r\nSubject: Question\r\n\r\nbody\r\n"
	if err := msg.Store(acct, "old-default-id", []byte(raw), followupNow); err != nil {
		t.Fatal(err)
	}
	if err := followup.Put(root, followup.Entry{
		Account: "work", ID: "old-default-id", MessageID: "<mine-1@example.com>",
		Subject: "Question", Sent: followupNow.Add(-time.Hour), Due: followupNow.Add(time.Hour), Created: followupNow,
	}); err != nil {
		t.Fatal(err)
	}

	rep, err := outlookids.Migrate(context.Background(), outlookids.Options{
		Account: acct, AccountName: "work", CacheRoot: root, Build: "test",
		Translate: func(_ context.Context, ids []email.ID) (map[email.ID]email.ID, error) {
			out := map[email.ID]email.ID{}
			for _, id := range ids {
				if id == "old-default-id" {
					out[id] = "new-immutable-id"
				}
			}
			return out, nil
		},
	})
	if err != nil {
		t.Fatalf("Migrate err = %v; rep = %+v", err, rep)
	}
	if ok, _ := msg.Exists(acct, "new-immutable-id"); !ok {
		t.Fatalf("precondition: migrated cache does not hold the message under its new ID; rep = %+v", rep)
	}

	got := loadFollowups(t, root)
	if len(got) != 1 {
		t.Fatalf("record = %+v; want one entry", got)
	}
	if got[0].ID != "new-immutable-id" {
		t.Errorf("after ID migration follow-up entry ID = %s, want new-immutable-id (renamed with the cache)", got[0].ID)
	}
}
