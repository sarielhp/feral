package watcher

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/mute"
)

// A batch archive that partly succeeds is not a total failure: the messages
// the server accepted are archived and must stay silent, and only the ones
// PartialMoveError names as refused are left in the inbox to announce. The
// mailclient contract (PartialMoveError, and CheckingMailClient reconciling
// what moved) is that everything not named as failed is on the server's new
// side; AGENTS.md likewise says a muted message is silent once it is
// archived and only a failed archive announces it.
func TestArchiveMutedPartialMoveAnnouncesOnlyFailed(t *testing.T) {
	rep := &recordingReporter{}
	configDir := t.TempDir()
	deps := Deps{
		Config: &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: t.TempDir(), ConfigDir: configDir}},
	}
	account := cfg_acc.AccountConfig{Name: "work", Type: "jmap"}

	path, err := mute.Path(configDir, "work")
	if err != nil {
		t.Fatal(err)
	}
	list := &mute.List{}
	list.Add(mute.Thread{Key: "<root@example.com>", Scheme: mute.SchemeHeaderRoot, MutedAt: fixedNow()})
	if err := list.Save(path); err != nil {
		t.Fatal(err)
	}

	deps.Archive = func(_ context.Context, _ cfg_acc.AccountConfig, _ []email.ID) error {
		return &mailclient.PartialMoveError{
			Failed: []email.ID{"m2"},
			Err:    errors.New("server refused m2"),
		}
	}

	mk := func(id, messageID, references string) *email.Email {
		return &email.Email{ID: email.ID(id), MessageID: email.HeaderID(messageID), References: references}
	}
	arrivals := []*email.Email{
		mk("m1", "<m1@example.com>", "<root@example.com>"),
		mk("m2", "<m2@example.com>", "<root@example.com>"),
		mk("b", "<b@example.com>", ""),
	}

	got := deps.archiveMuted(context.Background(), rep, account, arrivals)
	ids := make([]email.ID, 0, len(got))
	for _, em := range got {
		ids = append(ids, em.ID)
	}
	if want := []email.ID{"m2", "b"}; !slices.Equal(ids, want) {
		t.Fatalf("arrivals left to announce = %v, want %v (m1 was archived, so it must stay silent; only the refused m2 and the unmuted b remain)", ids, want)
	}
}
