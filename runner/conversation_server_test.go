package runner

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// The service asks the client it was given (or built) for the server's
// thread, unions it with the cache under the header rule, saves the
// result -- and when the server ask fails, saves the cache answer with
// the failure in its warning instead of failing the build.
func TestConversationServiceWithServerClient(t *testing.T) {
	acc := cachedir.At(t.TempDir())
	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	rawA := "Message-ID: <a@x>\r\nDate: " + base.Format(time.RFC1123Z) +
		"\r\nFrom: Alice <alice@example.com>\r\nSubject: hi\r\n\r\nbody\r\n"
	rawB := "Message-ID: <b@x>\r\nReferences: <a@x>\r\nDate: " + base.Add(time.Hour).Format(time.RFC1123Z) +
		"\r\nFrom: Me <me@example.com>\r\nTo: alice@example.com\r\nSubject: Re: hi\r\n\r\nbody\r\n"
	if err := msg.Store(acc, "a", []byte(rawA), base); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"a"}); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{
		AccountCache: acc,
		Accounts:     []cfg_acc.AccountConfig{{Name: "Work", Username: "me@example.com"}},
	}
	seed := &email.Email{ID: "a", Subject: "hi", MessageID: "<a@x>"}
	now := func() time.Time { return base.Add(2 * time.Hour) }

	mock := &mailclient.MockMailClient{
		RawMessages:      map[email.ID][]byte{"b": []byte(rawB)},
		ConversationRefs: []cfg_acc.MessageFolderRef{{MessageID: "b", Folder: "Sent"}},
	}
	svc := ConversationService{Now: now, Client: mock}
	res, err := svc.Conversation(context.Background(), cfg, seed)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.IDs) != 2 || res.IDs[1] != "b" {
		t.Fatalf("result IDs = %v, want the cache message plus the server candidate", res.IDs)
	}
	if res.Warning != "" {
		t.Errorf("Warning = %q, want none", res.Warning)
	}
	if mock.LastConversationID != "a" {
		t.Errorf("client asked for %q, want a", mock.LastConversationID)
	}
	vm, err := virtual.Load(acc, res.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(vm.MessageIDs) != 2 || vm.FolderMap["b"] != "Sent" {
		t.Errorf("saved mailbox = %+v, want both messages with b in Sent", vm)
	}

	// The server ask fails: the cache answer (the seed alone, in the
	// fallback window) is saved with the warning, not an error.
	failing := &mailclient.MockMailClient{
		FailOn: map[string]error{"ConversationCandidates": errors.New("boom")},
	}
	svc = ConversationService{Now: now, Client: failing}
	res, err = svc.Conversation(context.Background(), cfg, seed)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.IDs) != 1 || res.IDs[0] != "a" {
		t.Errorf("cache-only result IDs = %v, want [a]", res.IDs)
	}
	if !strings.Contains(res.Warning, "boom") {
		t.Errorf("Warning = %q, want the server failure named", res.Warning)
	}
}
