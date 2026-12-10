package snooze

import (
	"context"
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// A client wrapped in the read-only decorator -- the factory's
// Checking(ReadOnly(backend)) stack when the account refuses writes only
// through that decorator -- simulates MarkAsUnread and MoveEmail without
// touching the server. Waking through it must keep the entry and leave
// the local read cache alone: otherwise the record is deleted and the
// message marked unread locally for a move back that never happened,
// stranding it in the snooze folder with nothing left to bring it back.
func TestWakeRefusesReadOnlyDecorator(t *testing.T) {
	root := t.TempDir()
	raw := newClient(t, root, "work")
	if raw.Cfg.ReadOnly || raw.Cfg.DryRun {
		t.Fatalf("precondition: cfg ReadOnly=%v DryRun=%v; want both false", raw.Cfg.ReadOnly, raw.Cfg.DryRun)
	}
	seed(t, root, Entry{Account: "work", ID: "m1", Until: t0, Folder: FolderName, FromFolder: "INBOX", Subject: "Lunch"})
	if err := cache.MarkIDsRead(raw.Cfg.AccountCache, []email.ID{"m1"}, nil); err != nil {
		t.Fatal(err)
	}
	decorated := mailclient.NewCheckingMailClient(
		mailclient.NewReadOnlyMailClient(raw, "work"), "work", nil)
	if !mailclient.Refuses(decorated) {
		t.Fatal("precondition: decorated client does not refuse mutations")
	}
	w := &Waker{
		Root:     root,
		Accounts: []cfg_acc.AccountConfig{{Name: "work"}},
		Reporter: &warnings{},
		ClientFor: func(cfg_acc.AccountConfig) (WakeClient, error) {
			return decorated, nil
		},
	}

	woken, err := w.Wake(context.Background(), load(t, root))
	if err == nil {
		t.Fatalf("woke through a simulating read-only client: woken=%v err=nil; want a refusal that keeps the entry", woken)
	}
	if len(woken) != 0 {
		t.Fatalf("reported woken %v through a simulating client; want none", woken)
	}
	if got := load(t, root); len(got) != 1 || got[0].ID != "m1" {
		t.Fatalf("entry after a simulated wake = %+v; want the m1 entry kept, so the message is not stranded", got)
	}
	if !cache.LoadReadState(raw.Cfg.AccountCache)["m1"] {
		t.Fatal("local read cache marks m1 unread for a wake that did not happen; want it still read")
	}
	if len(raw.MarkedUnread) != 0 || len(raw.MovedEmails) != 0 {
		t.Fatalf("server mutated: unread %v moved %+v; want untouched", raw.MarkedUnread, raw.MovedEmails)
	}
}
