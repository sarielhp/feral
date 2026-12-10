package imap

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// Folder listing names nested and non-ASCII folders as the server
// reports them, with the leaf as Name and the path as FullName.
func TestGetLabelItemsNestedAndNonASCII(t *testing.T) {
	h := startMemServer(t)
	h.createFolder(t, "Projects")
	h.createFolder(t, "Projects/Slack")
	h.createFolder(t, "עבודה")
	h.createFolder(t, "עבודה/חופשה")

	client := h.newTestClient(t)
	items, err := client.GetLabelItems()
	if err != nil {
		t.Fatalf("GetLabelItems: %v", err)
	}
	byFull := make(map[string]cfg_acc.Item)
	for _, item := range items {
		byFull[item.FullName] = item
	}
	for _, want := range []string{"INBOX", "Projects", "Projects/Slack", "עבודה", "עבודה/חופשה"} {
		got, ok := byFull[want]
		if !ok {
			t.Errorf("listing is missing %q (have %v)", want, keysOf(byFull))
			continue
		}
		if !got.IsLabel {
			t.Errorf("%q is not marked as a label", want)
		}
	}
	if got := byFull["Projects/Slack"].Name; got != "Slack" {
		t.Errorf("leaf of Projects/Slack = %q, want Slack", got)
	}
	if got := byFull["עבודה/חופשה"].Name; got != "חופשה" {
		t.Errorf("leaf of עבודה/חופשה = %q, want חופשה", got)
	}

	matching, err := client.GetMatchingLabels("proj")
	if err != nil {
		t.Fatalf("GetMatchingLabels: %v", err)
	}
	if want := []string{"Projects", "Projects/Slack"}; !slices.Equal(matching, want) {
		t.Errorf("GetMatchingLabels(proj) = %v, want %v", matching, want)
	}
}

func keysOf(m map[string]cfg_acc.Item) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Fetching a folder syncs its index newest-first by internal date,
// caches the bodies, and records the server's \Seen flags as read
// state. Reading afterwards goes through the accessor.
func TestFetchAndDownloadEmailsSyncsFolder(t *testing.T) {
	h := startMemServer(t)
	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("oldest", "a@example.com"), base)
	h.appendMessage(t, "INBOX", rawMessage("newest", "b@example.com"), base.Add(2*time.Hour), goimap.FlagSeen)
	h.appendMessage(t, "INBOX", rawMessage("middle", "c@example.com"), base.Add(time.Hour))

	client := h.newTestClient(t)
	ids, err := client.FetchAndDownloadEmails(label.FromServer("INBOX"), "")
	if err != nil {
		t.Fatalf("FetchAndDownloadEmails: %v", err)
	}
	if len(ids) != 3 {
		t.Fatalf("FetchAndDownloadEmails returned %d ids, want 3", len(ids))
	}
	subjects := make([]string, len(ids))
	for i, id := range ids {
		summary, sumErr := client.GetMessageSummary(id)
		if sumErr != nil {
			t.Fatalf("summary %d: %v", i, sumErr)
		}
		subjects[i] = summary.Subject
		ref, parseErr := parseID(id)
		if parseErr != nil {
			t.Fatalf("parseID(%q): %v", id, parseErr)
		}
		if ref.folder != "INBOX" {
			t.Errorf("id %q names folder %q, want INBOX", id, ref.folder)
		}
	}
	if want := []string{"newest", "middle", "oldest"}; !slices.Equal(subjects, want) {
		t.Errorf("subjects = %v, want newest-first %v", subjects, want)
	}

	indexed, err := folderindex.IDs(client.cacheDir(), "INBOX")
	if err != nil {
		t.Fatalf("folderindex.IDs: %v", err)
	}
	if !slices.Equal(indexed, ids) {
		t.Errorf("folder index = %v, want %v", indexed, ids)
	}

	read := cache.LoadReadState(client.cacheDir())
	if !read[ids[0]] {
		t.Error("the server-seen message is not marked read in the cache")
	}
	if read[ids[1]] || read[ids[2]] {
		t.Error("an unseen message is marked read in the cache")
	}

	raw, err := client.GetRawMessage(ids[2])
	if err != nil {
		t.Fatalf("GetRawMessage: %v", err)
	}
	if !strings.Contains(string(raw), "Body of oldest") {
		t.Errorf("oldest body = %q, want the oldest message", raw)
	}
	if exists, _ := msg.Exists(client.cacheDir(), ids[2]); !exists {
		t.Error("the oldest message was not cached by the sync")
	}
}

// The configured limit bounds a sync to the newest messages.
func TestFetchAndDownloadEmailsHonoursLimit(t *testing.T) {
	h := startMemServer(t)
	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	for i, subject := range []string{"first", "second", "third"} {
		h.appendMessage(t, "INBOX", rawMessage(subject, "a@example.com"), base.Add(time.Duration(i)*time.Hour))
	}
	client := h.newClientWithLimit(t, 2)
	ids, err := client.FetchAndDownloadEmails(label.FromServer("INBOX"), "")
	if err != nil {
		t.Fatalf("FetchAndDownloadEmails: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("limited sync returned %d ids, want 2", len(ids))
	}
	summary, err := client.GetMessageSummary(ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if summary.Subject != "third" {
		t.Errorf("newest kept subject = %q, want third", summary.Subject)
	}
}

// Reading through EXAMINE + BODY.PEEK leaves every message's \Seen
// flag on the server exactly as it was.
func TestReadingLeavesMessagesUnseen(t *testing.T) {
	h := startMemServer(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("unread one", "a@example.com"), at)
	h.appendMessage(t, "INBOX", rawMessage("read one", "a@example.com"), at.Add(time.Hour), goimap.FlagSeen)

	unseenBefore := serverUnseen(t, h, "INBOX")
	client := h.newTestClient(t)
	ids, err := client.FetchAndDownloadEmails(label.FromServer("INBOX"), "")
	if err != nil {
		t.Fatalf("FetchAndDownloadEmails: %v", err)
	}
	for _, id := range ids {
		if _, err := client.GetRawMessage(id); err != nil {
			t.Fatalf("GetRawMessage(%s): %v", id, err)
		}
		if _, err := client.GetMessageSummary(id); err != nil {
			t.Fatalf("GetMessageSummary(%s): %v", id, err)
		}
	}
	if unseenAfter := serverUnseen(t, h, "INBOX"); unseenAfter != unseenBefore {
		t.Errorf("unseen count changed by reading: before %d, after %d", unseenBefore, unseenAfter)
	}
}

// serverUnseen asks the in-memory server directly, bypassing the
// backend under test.
func serverUnseen(t *testing.T, h *memHarness, folder string) uint32 {
	t.Helper()
	status, err := h.user.Status(folder, &goimap.StatusOptions{NumUnseen: true})
	if err != nil {
		t.Fatalf("server STATUS %q: %v", folder, err)
	}
	if status.NumUnseen == nil {
		t.Fatalf("server STATUS %q returned no unseen count", folder)
	}
	return *status.NumUnseen
}

// A cancelled context refuses accessor work before any network call.
func TestAccessorHonoursCancellation(t *testing.T) {
	backendtest.AssertAccessorHonorsCancellation(t, &client{})
}

// Validate proves a LOGIN against the test server.
func TestValidateLogsIn(t *testing.T) {
	h := startMemServer(t)
	if err := h.newTestClient(t).Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

// Every mutator on the backend itself refuses with ErrUnsupported:
// reaching this client directly (no read-only decorator) must still
// change nothing on the server.
func TestMutatorsAllUnsupported(t *testing.T) {
	client := &client{}
	ids := []email.ID{"imap1.x.1.1"}
	ops := []struct {
		name string
		run  func() error
	}{
		{"RenameLabel", func() error { return client.RenameLabel(label.FromServer("a"), label.FromServer("b")) }},
		{"FixLabels", client.FixLabels},
		{"DeleteLabel", func() error { return client.DeleteLabel(label.FromServer("a")) }},
		{"EnsureLabelExists", func() error { return client.EnsureLabelExists(label.FromServer("a")) }},
		{"MoveEmail", func() error { return client.MoveEmail(ids, label.FromServer("a"), label.FromServer("b")) }},
		{"CopyEmail", func() error { return client.CopyEmail(ids, label.FromServer("a"), label.FromServer("b")) }},
		{"MarkAsRead", func() error { return client.MarkAsRead(ids) }},
		{"MarkAsUnread", func() error { return client.MarkAsUnread(ids) }},
		{"SetFlagged", func() error { return client.SetFlagged(ids, true) }},
		{"MoveToInbox", func() error { return client.MoveToInbox(ids, label.FromServer("a")) }},
		{"UploadRawEmail", func() error { _, err := client.UploadRawEmail([]byte("x"), label.FromServer("a")); return err }},
		{"DeleteMessages", func() error { return client.DeleteMessages(ids, label.FromServer("a")) }},
		{"ReportSpam", func() error { return client.ReportSpam(ids, label.FromServer("a")) }},
		{"MoveAllSpam", func() error { return client.MoveAllSpam(label.FromServer("a")) }},
		{"DeleteAllSpam", client.DeleteAllSpam},
		{"ShowPoliticalSpam", func() error { return client.ShowPoliticalSpam(true) }},
		{"ShowPoliticalSpamAudit", func() error { return client.ShowPoliticalSpam(false) }},
		{"LearnSpam", client.LearnSpam},
		{"CheckAndApplyRules", func() error { _, err := client.CheckAndApplyRules(ids, label.FromServer("a"), ""); return err }},
		{"ExportRules", client.ExportRules},
		{"DeleteFilter", func() error { return client.DeleteFilter("1") }},
		{"SendEmail", func() error { return client.SendEmail([]byte("x")) }},
	}
	for _, op := range ops {
		t.Run(op.name, func(t *testing.T) {
			err := op.run()
			if err == nil {
				t.Fatalf("%s returned nil", op.name)
			}
			if !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("%s = %v, want wraps errors.ErrUnsupported", op.name, err)
			}
		})
	}
}
