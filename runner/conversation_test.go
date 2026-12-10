package runner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/related"
)

func TestConversationServiceBuildsAndSaves(t *testing.T) {
	acc := cachedir.At(t.TempDir())
	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	raws := map[email.ID]string{
		"a": "Message-ID: <a@x>\r\nDate: " + base.Format(time.RFC1123Z) + "\r\nFrom: Alice <alice@example.com>\r\nSubject: hi\r\n\r\nbody\r\n",
		"b": "Message-ID: <b@x>\r\nReferences: <a@x>\r\nDate: " + base.Add(time.Hour).Format(time.RFC1123Z) + "\r\nFrom: Me <me@example.com>\r\nTo: alice@example.com\r\nSubject: Re: hi\r\n\r\nbody\r\n",
	}
	for id, raw := range raws {
		if err := msg.Store(acc, id, []byte(raw), base); err != nil {
			t.Fatal(err)
		}
	}
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{
		AccountCache: acc,
		Accounts:     []cfg_acc.AccountConfig{{Name: "Work", Username: "me@example.com"}},
	}
	seed := &email.Email{ID: "b", Subject: "Re: hi", MessageID: "<b@x>", References: "<a@x>"}
	svc := ConversationService{Now: func() time.Time { return base.Add(2 * time.Hour) }}
	res, err := svc.Conversation(context.Background(), cfg, seed)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.IDs) != 2 || res.Name != "thread: Re: hi" {
		t.Fatalf("result = %+v, want the two-message thread saved as thread: Re: hi", res)
	}
	vm, err := virtual.Load(acc, res.Name)
	if err != nil {
		t.Fatalf("the built conversation must be saved where the TUI opens it: %v", err)
	}
	if len(vm.MessageIDs) != 2 || vm.FolderMap["a"] != "inbox" {
		t.Errorf("saved mailbox = %+v", vm)
	}

	// No cache selected is refused before anything is read.
	if _, err := svc.Conversation(context.Background(), &cfg_g.Config{}, seed); !errors.Is(err, related.ErrNoCache) {
		t.Errorf("err = %v, want ErrNoCache", err)
	}

	// A cancelled build saves nothing under a new name.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	seed2 := &email.Email{ID: "a", Subject: "hi", MessageID: "<a@x>"}
	if _, err := svc.Conversation(ctx, cfg, seed2); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if _, err := virtual.Load(acc, "thread: hi"); err == nil {
		t.Error("a cancelled build must not save a mailbox")
	}
}
