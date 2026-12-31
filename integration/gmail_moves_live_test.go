package integration

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/organize"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/snooze"
)

// These tests check what snooze and the TUI's undo do on a real Gmail
// account. Unlike the rest of the mutation suite they reach past run-named
// folders, because what they test lives there: a woken message goes to INBOX,
// a spam mark to SPAM, an archive out of INBOX, a draft to DRAFT and TRASH, and
// snooze uses the account's
// Snoozed label (created if missing, removed again only if this test created
// it). They run under the same guards -- FERAL_LIVE_MUTATE, an explicitly
// named account, account_type "test" -- and each permanently deletes the
// messages it uploaded, so INBOX and SPAM are left as they were.

// gmailMutationClient is the mutation client, for a Gmail test account only.
func gmailMutationClient(t *testing.T) (mailclient.MailClient, cfg_acc.AccountConfig) {
	t.Helper()
	client, acc := mutationClientAccount(t)
	if !strings.EqualFold(acc.Type, "gmail") {
		t.Skipf("account %q is %s; these checks are for Gmail", acc.Name, acc.Type)
	}
	return client, acc
}

// seedOne uploads one fixture into a new run-named folder and returns the
// folder, the message's ID and its subject. The message is deleted at the
// end of the test, wherever it went.
func seedOne(t *testing.T, client mailclient.MailClient, suffix string) (string, email.ID, string) {
	t.Helper()
	folder := runFolder(suffix)
	cleanupFolders(t, client, folder)
	subjects := seedFolder(t, client, folder, "plain-01")
	ids := idsFor(t, client, folder, subjects)
	if len(ids) != 1 {
		t.Fatalf("found %d copies of %q in %q, want 1", len(ids), subjects[0], folder)
	}
	id := email.ID(ids[0])
	t.Cleanup(func() {
		if err := client.DeleteMessages([]email.ID{id}, label.FromServer(folder)); err != nil {
			t.Logf("could not delete test message %s: %v", id, err)
		}
	})
	return folder, id, subjects[0]
}

// requireIn fails unless subject is in folder, and fails if it is in any of
// notIn.
func requireIn(t *testing.T, client mailclient.MailClient, subject, folder string, notIn ...string) {
	t.Helper()
	if !subjectsIn(t, client, folder)[subject] {
		t.Errorf("%q is not in %s", subject, folder)
	}
	for _, other := range notIn {
		if subjectsIn(t, client, other)[subject] {
			t.Errorf("%q is still in %s", subject, other)
		}
	}
}

// snoozeOneMessage snoozes the message into the Snoozed label, removing the
// label at the end if this test created it.
func snoozeOneMessage(t *testing.T, client mailclient.MailClient, acc cfg_acc.AccountConfig, folder string, id email.ID, subject string) (string, time.Time) {
	t.Helper()
	existing, err := client.GetMatchingLabels(snooze.FolderName)
	if err != nil {
		t.Fatalf("listing labels: %v", err)
	}
	root, now := t.TempDir(), time.Now()
	entries, err := snooze.Snooze(client, snooze.Request{Root: root, Account: acc.Name, Until: now.Add(time.Hour), Now: now},
		[]snooze.Item{{ID: id, Folder: folder, Subject: subject}})
	if err != nil {
		t.Fatalf("snooze (Gmail may have refused a user label %q): %v", snooze.FolderName, err)
	}
	if !containsFold(existing, snooze.FolderName) {
		cleanupFolders(t, client, entries[0].Folder)
	}
	requireIn(t, client, subject, entries[0].Folder, folder)
	return root, now
}

func gmailWaker(root string, client mailclient.MailClient, acc cfg_acc.AccountConfig) *snooze.Waker {
	return &snooze.Waker{
		Root:      root,
		Accounts:  []cfg_acc.AccountConfig{acc},
		ClientFor: func(cfg_acc.AccountConfig) (snooze.WakeClient, error) { return client, nil },
		Reporter:  report.Discard(),
	}
}

// TestMutationGmailSnoozeAndWake: Gmail accepts a user label named Snoozed
// (it has a Snoozed feature of its own), snooze files the message there, and
// waking it brings it to the inbox and clears its record.
func TestMutationGmailSnoozeAndWake(t *testing.T) {
	client, acc := gmailMutationClient(t)
	folder, id, subject := seedOne(t, client, "snooze")
	root, now := snoozeOneMessage(t, client, acc, folder, id, subject)

	woken, err := gmailWaker(root, client, acc).Due(context.Background(), now.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("waking: %v", err)
	}
	if len(woken) != 1 {
		t.Fatalf("woke %d messages, want 1", len(woken))
	}
	requireIn(t, client, subject, client.InboxFolder().String(), snooze.FolderName)
	if f, err := snooze.Load(root); err != nil || len(f.Entries) != 0 {
		t.Errorf("the snooze record after waking = %+v, %v; want empty", f, err)
	}
}

// TestMutationGmailWakeOfDeletedMessageKeepsEntry: a snoozed message deleted
// on the server before it is due must keep its entry and be reported, never
// be dropped as woken -- which depends on Gmail refusing a modify of a
// message that no longer exists rather than answering success.
func TestMutationGmailWakeOfDeletedMessageKeepsEntry(t *testing.T) {
	client, acc := gmailMutationClient(t)
	folder, id, subject := seedOne(t, client, "snoozegone")
	root, now := snoozeOneMessage(t, client, acc, folder, id, subject)

	if err := client.DeleteMessages([]email.ID{id}, label.FromServer(snooze.FolderName)); err != nil {
		t.Fatalf("deleting the snoozed message: %v", err)
	}
	woken, err := gmailWaker(root, client, acc).Due(context.Background(), now.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("waking: %v", err)
	}
	if len(woken) != 0 {
		t.Errorf("woke %d messages; a deleted message cannot be woken", len(woken))
	}
	if f, err := snooze.Load(root); err != nil || len(f.Entries) != 1 {
		t.Errorf("the snooze record = %+v, %v; want the deleted message's entry kept", f, err)
	}
}

// TestMutationGmailUndoSpam: the TUI's undo of a spam mark moves the message
// from the spam target back to the folder it came from.
func TestMutationGmailUndoSpam(t *testing.T) {
	client, _ := gmailMutationClient(t)
	folder, id, subject := seedOne(t, client, "undospam")
	spamTarget, err := organize.ResolveSpamTarget(client)
	if err != nil {
		t.Fatalf("resolving the spam folder: %v", err)
	}

	if err := client.ReportSpam([]email.ID{id}, label.FromServer(folder)); err != nil {
		t.Fatalf("ReportSpam: %v", err)
	}
	requireIn(t, client, subject, spamTarget.String(), folder)

	if err := client.MoveEmail([]email.ID{id}, spamTarget, label.FromServer(folder)); err != nil {
		t.Fatalf("moving back out of %s, as undo does: %v", spamTarget, err)
	}
	requireIn(t, client, subject, folder, spamTarget.String())
}

// TestMutationGmailUndoArchive: the TUI's undo of an archive moves the
// message from the archive target back to the inbox; on an account with no
// Archive label that takes no label off, only puts INBOX back.
func TestMutationGmailUndoArchive(t *testing.T) {
	client, _ := gmailMutationClient(t)
	folder, id, subject := seedOne(t, client, "undoarchive")
	inbox := client.InboxFolder()
	archive, err := organize.ResolveArchiveTarget(client)
	if err != nil {
		t.Fatalf("resolving the archive target: %v", err)
	}
	t.Logf("archive target: %q", archive)

	if err := client.MoveEmail([]email.ID{id}, label.FromServer(folder), inbox); err != nil {
		t.Fatalf("moving the message into the inbox: %v", err)
	}
	if err := client.MoveEmail([]email.ID{id}, inbox, archive); err != nil {
		t.Fatalf("archiving: %v", err)
	}
	if subjectsIn(t, client, inbox.String())[subject] {
		t.Fatalf("%q is still in the inbox after archiving", subject)
	}

	if err := client.MoveEmail([]email.ID{id}, archive, inbox); err != nil {
		t.Fatalf("moving back from %s, as undo does: %v", archive, err)
	}
	requireIn(t, client, subject, inbox.String())
}

// TestMutationGmailDraftUploadAndRetire does to a server draft what compose
// does: uploads a copy to the resolved Drafts folder, then retires it to the
// trash. Gmail names the label DRAFT -- it refuses to create DRAFTS -- and
// lets no edit add DRAFT to a message or take it off, so both steps depend on
// how the backend names and moves it.
func TestMutationGmailDraftUploadAndRetire(t *testing.T) {
	client, _ := gmailMutationClient(t)
	drafts, err := organize.ResolveDraftsTarget(client)
	if err != nil {
		t.Fatalf("resolving the drafts folder: %v", err)
	}
	trash, err := organize.ResolveTrashTarget(client)
	if err != nil {
		t.Fatalf("resolving the trash: %v", err)
	}
	subject := runFolder("draft")
	raw := []byte("From: probe@feral-test.example\r\nTo: probe@feral-test.example\r\nSubject: " + subject +
		"\r\nMessage-ID: <" + subject + "@feral-test.example>\r\n\r\nA draft.\r\n")

	id, err := client.UploadRawEmail(raw, drafts)
	if err != nil {
		t.Fatalf("uploading a draft to %s: %v", drafts, err)
	}
	t.Cleanup(func() {
		if err := client.DeleteMessages([]email.ID{id}, drafts); err != nil {
			t.Logf("could not delete test draft %s: %v", id, err)
		}
	})
	requireIn(t, client, subject, drafts.String())

	if err := client.MoveEmail([]email.ID{id}, drafts, trash); err != nil {
		t.Fatalf("retiring the draft to %s: %v", trash, err)
	}
	requireIn(t, client, subject, trash.String(), drafts.String())

	if err := client.MoveEmail([]email.ID{id}, trash, drafts); err != nil {
		t.Fatalf("moving the draft back, as undo does: %v", err)
	}
	requireIn(t, client, subject, drafts.String(), trash.String())
}
