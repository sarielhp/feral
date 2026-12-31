package integration

import (
	"errors"
	"slices"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// answer is what a change of a permanently deleted message comes back as.
type answer string

const (
	done    answer = "done"    // the server says it did it
	gone    answer = "gone"    // ErrMessageGone
	refused answer = "refused" // another error
)

func answerOf(err error) answer {
	switch {
	case err == nil:
		return done
	case errors.Is(err, mailclient.ErrMessageGone):
		return gone
	}
	return refused
}

// refusals is what each server answered on 2026-12-21, which the fakes in
// the backends' own tests imitate. Two facts in it are easy to get wrong.
// Gmail's batch calls answer success for a message that is not there; only a
// move or copy of one message, which goes through messages.modify, says so.
// Outlook keeps a permanently deleted message in Recoverable Items, where its
// ID still works: it can be marked, copied, and moved back into a folder.
var refusals = map[string]map[string]answer{
	"gmail":   {"mark read": done, "flag": done, "copy": gone, "move": gone, "delete": done},
	"outlook": {"mark read": done, "flag": refused, "copy": done, "move": done, "delete": done},
}

func TestMutationRefusals(t *testing.T) {
	client, acct := mutationClientAccount(t)
	want, ok := refusals[acct.Type]
	if !ok {
		t.Skipf("no recorded answers for a %s account", acct.Type)
	}
	src, dst, missing := runFolder("refuse_src"), runFolder("refuse_dst"), label.FromServer(runFolder("never_made"))
	cleanupFolders(t, client, src, dst)
	subjects := seedFolder(t, client, src, "plain-01", "plain-02")
	if err := client.EnsureLabelExists(label.FromServer(dst)); err != nil {
		t.Fatal(err)
	}
	ids := email.IDs(idsFor(t, client, src, subjects))
	if len(ids) != 2 {
		t.Fatalf("seeded 2 messages, found %d", len(ids))
	}
	from, to := label.FromServer(src), label.FromServer(dst)
	deleted, live := ids[:1], ids[1:]
	if err := client.DeleteMessages(deleted, from); err != nil {
		t.Fatal(err)
	}

	for _, op := range []struct {
		name string
		run  func([]email.ID) error
	}{
		{"mark read", client.MarkAsRead},
		{"flag", func(ids []email.ID) error { return client.SetFlagged(ids, true) }},
		{"copy", func(ids []email.ID) error { return client.CopyEmail(ids, from, to) }},
		{"move", func(ids []email.ID) error { return client.MoveEmail(ids, from, to) }},
		{"delete", func(ids []email.ID) error { return client.DeleteMessages(ids, from) }},
	} {
		if err := op.run(deleted); answerOf(err) != want[op.name] {
			t.Errorf("%s of a deleted message: %s, recorded %s (%v)", op.name, answerOf(err), want[op.name], err)
		}
	}

	// Beside a message that is there, a refusal must not hide its success.
	err := client.SetFlagged(ids, true)
	if accepted := mailclient.AcceptedIDs(ids, err); !slices.Contains(accepted, live[0]) {
		t.Errorf("flagging a deleted and a live message accepted %v (%v), want the live one", accepted, err)
	}
	if listed, err := client.FetchAndDownloadEmails(missing, ""); err == nil {
		t.Errorf("a folder that does not exist was listed as holding %v", listed)
	}
	if err := client.DeleteLabel(missing); err == nil {
		t.Error("deleting a folder that does not exist was reported as done")
	}
}
