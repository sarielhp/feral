package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/folderindex"
)

// ownInboxItem is the index of this account's inbox on F5's copy page, or -1.
func ownInboxItem(m *tuiModel) int {
	for i, it := range m.copyTargetItems() {
		if it.kind == spamMenuKindCopyToOwnInbox {
			return i
		}
	}
	return -1
}

// runOwnInboxCopy opens F5, opens its copy page, chooses this account's
// inbox and delivers the answer.
func runOwnInboxCopy(t *testing.T, m *tuiModel) {
	t.Helper()
	press(m, "f5")
	m.spamMenuCursor = len(m.spamMenuItems()) - 1
	press(m, "enter")
	if !m.spamMenuCopying {
		t.Fatal("the copy entry did not open the inboxes")
	}
	i := ownInboxItem(m)
	if i < 0 {
		t.Fatal("F5 does not offer the copy to Inbox")
	}
	m.spamMenuCursor = i
	cmd := press(m, "enter")
	if m.spamMenuOpen {
		t.Fatal("the menu stayed open")
	}
	if cmd == nil {
		return
	}
	if msg, ok := cmd().(accountCopyDoneMsg); ok {
		m.Update(msg)
	}
}

func TestCopyToOwnInbox_OfferedOnlyAwayFromTheInbox(t *testing.T) {
	m, _ := setupTestSpamMenuModel(t, false)
	for _, folder := range []string{"INBOX", "Inbox", UnifiedInboxFolder} {
		m.currentF = folder
		if ownInboxItem(m) >= 0 {
			t.Errorf("offered in %q", folder)
		}
	}
	m.currentF = "Projects/Lean"
	if ownInboxItem(m) < 0 {
		t.Error("not offered in another folder")
	}
}

func TestCopyToOwnInbox_CopiesFromTheFolderShown(t *testing.T) {
	m, mock := setupTestSpamMenuModel(t, false)
	m.currentF = "Projects/Lean"
	runOwnInboxCopy(t, m)
	if len(mock.CopiedEmails) != 1 {
		t.Fatalf("copies = %+v, want one", mock.CopiedEmails)
	}
	c := mock.CopiedEmails[0]
	if c.SourceLabel != "Projects/Lean" || c.DestLabel != "INBOX" || len(c.MessageIDs) != 1 || c.MessageIDs[0] != "msg-1" {
		t.Errorf("copy = %+v", c)
	}
	if len(mock.MovedEmails) != 0 {
		t.Error("a copy moved the message")
	}
	if !strings.Contains(m.notice, "Copied message to Inbox") {
		t.Errorf("notice = %q", m.notice)
	}
}

func TestCopyToOwnInbox_AlreadyThereCopiesNothing(t *testing.T) {
	m, mock := setupTestSpamMenuModel(t, false)
	m.currentF = "Projects/Lean"
	if err := folderindex.Add(m.cfg.AccountCache, "INBOX", "msg-1"); err != nil {
		t.Fatal(err)
	}
	runOwnInboxCopy(t, m)
	if len(mock.CopiedEmails) != 0 {
		t.Fatalf("copied a message already in the inbox: %+v", mock.CopiedEmails)
	}
	if !strings.Contains(m.notice, "Already in Inbox") {
		t.Errorf("notice = %q", m.notice)
	}
}

func TestCopyToOwnInbox_ReadOnlyCopiesNothing(t *testing.T) {
	m, mock := setupTestSpamMenuModel(t, true)
	m.currentF = "Projects/Lean"
	runOwnInboxCopy(t, m)
	if len(mock.CopiedEmails) != 0 {
		t.Fatalf("--read-only copied: %+v", mock.CopiedEmails)
	}
	assertReadOnlyNotice(t, m, "Simulated: would copy 1 to Inbox — nothing changed")
}
