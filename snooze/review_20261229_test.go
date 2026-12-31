package snooze

import (
	"errors"
	"testing"
	"time"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

type reviewMove struct {
	*mailclient.MockMailClient
	later Entry
	root  string
}

func (m reviewMove) MoveEmail([]email.ID, label.Folder, label.Folder) error {
	if _, err := Put(m.root, m.later, false); err != nil {
		return err
	}
	return errors.New("first move was refused")
}

func TestReviewDec29SnoozeRollback(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	req := Request{Root: root, Account: "demo", Now: now, Until: now.Add(time.Hour)}
	later := Entry{Account: req.Account, ID: "m", Until: now.Add(2 * time.Hour), Folder: "Snoozed"}
	client := reviewMove{&mailclient.MockMailClient{}, later, root}
	_, err := snoozeOne(client, req, label.FromServer("Snoozed"), Item{ID: "m", Folder: "Inbox"})
	if err == nil {
		t.Fatal("expected refusal")
	}
	f, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Entries) != 1 || !f.Entries[0].Until.Equal(later.Until) {
		t.Fatalf("later snooze lost: %v", f.Entries)
	}
}
