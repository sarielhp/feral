package tui

import (
	"fmt"

	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"

	tea "github.com/charmbracelet/bubbletea"
)

// The F5 menu's "Copy message to Inbox": a copy of the current message into
// its own account's inbox, the original left where it is. It is offered
// only away from the inbox -- in another folder, or a search or saved set
// over one account -- and never in the unified inbox, whose every message is
// already in an inbox. A message a search found in the inbox is reported as
// already there rather than copied.

// sameFolder reports whether two folder names are one folder, as the cache
// keys them ("INBOX" and "Inbox" are one).
func sameFolder(a, b string) bool {
	return folderindex.SameFolder(a, b)
}

// offersCopyToOwnInbox reports whether F5 lists the copy to this account's
// inbox: there is a message, and the folder shown is not the inbox.
func (m *tuiModel) offersCopyToOwnInbox() bool {
	if m.currentEmailID() == "" || m.client == nil || isUnifiedInbox(m.currentF) {
		return false
	}
	inbox := m.client.InboxFolder().String()
	return inbox != "" && !sameFolder(m.currentF, inbox)
}

// copyCurrentToOwnInbox copies the current message into its account's inbox.
func (m *tuiModel) copyCurrentToOwnInbox() (tea.Model, tea.Cmd) {
	targetID := m.currentEmailID()
	if targetID == "" || m.client == nil {
		return m, nil
	}
	if m.isAccountReadOnly() {
		return m, m.showReadOnlyWould("copy", 1, "Inbox")
	}
	if m.isDryRun() {
		return m, m.showReadOnlyWould("copy", 1, "Inbox")
	}
	inbox := m.client.InboxFolder()
	if acc, err := cfg_g.Lookup(m.getAccounts(), m.currentMessageAccountName()); err == nil && acc.IsFolderReadOnly(inbox.String()) {
		m.err = fmt.Errorf("%s:%s is locked read-only; nothing can be copied into it", acc.Name, inbox)
		m.showError = true
		return m, nil
	}
	if m.isMessageInFolder(targetID, inbox.String()) {
		return m, m.showNotice("Already in Inbox; nothing copied")
	}
	plan := m.planAction([]email.ID{targetID}, m.currentF)
	return m, func() tea.Msg {
		client, src, err := m.target(plan, targetID)
		if err != nil {
			return accountCopyDoneMsg{dest: "Inbox", err: err}
		}
		dest := client.InboxFolder()
		if sameFolder(src, dest.String()) {
			return accountCopyDoneMsg{dest: "Inbox", existed: 1}
		}
		if err := client.CopyEmail([]email.ID{targetID}, label.FromServer(src), dest); err != nil {
			return accountCopyDoneMsg{dest: "Inbox", err: err}
		}
		return accountCopyDoneMsg{dest: "Inbox", copied: 1}
	}
}
