package tui

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/spam"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type spamMenuKind int

const (
	spamMenuKindSpam spamMenuKind = iota
	spamMenuKindUnspam
	spamMenuKindFlush
	spamMenuKindCopyToInbox
	spamMenuKindCopyToOwnInbox
	spamMenuKindCopyChooser
)

type spamMenuItem struct {
	kind    spamMenuKind
	label   string
	account string
}

type accountCopyDoneMsg struct {
	dest    string
	copied  int
	existed int
	err     error
}

// spamMenuItems builds the F5 dialog entries in display order. The first
// page is the fixed spam actions and, when there is an inbox to copy into,
// one entry that opens the second page: the inboxes themselves
// (copyTargetItems). One entry per account on the first page made the
// dialog grow with every account configured.
func (m *tuiModel) spamMenuItems() []spamMenuItem {
	if m.spamMenuCopying {
		return m.copyTargetItems()
	}
	items := []spamMenuItem{
		{kind: spamMenuKindSpam, label: "Spam current message"},
		{kind: spamMenuKindUnspam, label: "Unspam current message"},
		{kind: spamMenuKindFlush, label: "Move all [SPAM] to Spam folder"},
	}
	if len(m.copyTargetItems()) > 0 {
		items = append(items, spamMenuItem{kind: spamMenuKindCopyChooser, label: "Copy message to Inbox…"})
	}
	return items
}

// copyTargetItems are the inboxes the current message can be copied into:
// its own account's, when the folder shown is not that inbox, then every
// other writable non-mbox account's.
func (m *tuiModel) copyTargetItems() []spamMenuItem {
	var items []spamMenuItem
	cur := m.currentMessageAccountName()
	if m.offersCopyToOwnInbox() {
		name := "This account's"
		if acc, err := cfg_g.Lookup(m.getAccounts(), cur); err == nil && cur != "" {
			name = acc.GetDisplayName()
		}
		items = append(items, spamMenuItem{kind: spamMenuKindCopyToOwnInbox, label: name + " Inbox (this account)"})
	}
	for _, acc := range m.getAccounts() {
		if acc.IsMbox() || acc.ReadOnly {
			continue
		}
		if cur != "" && strings.EqualFold(acc.Name, cur) {
			continue
		}
		items = append(items, spamMenuItem{
			kind:    spamMenuKindCopyToInbox,
			label:   acc.GetDisplayName() + " Inbox",
			account: acc.Name,
		})
	}
	return items
}

// closeSpamMenu takes the F5 dialog down, both pages.
func (m *tuiModel) closeSpamMenu() {
	m.spamMenuOpen = false
	m.spamMenuCopying = false
}

func (m *tuiModel) currentMessageAccountName() string {
	if isUnifiedInbox(m.currentF) {
		if em := m.findEmailByID(m.currentEmailID()); em != nil && em.Account != "" {
			return em.Account
		}
	}
	if m.client != nil && m.client.Config() != nil && m.client.Config().SelectedAccount != "" {
		return string(m.client.Config().SelectedAccount)
	}
	if m.cfg != nil && m.cfg.SelectedAccount != "" {
		return string(m.cfg.SelectedAccount)
	}
	return ""
}

// openSpamMenu opens the F5 dialog in the index view.
func (m *tuiModel) openSpamMenu() (tea.Model, tea.Cmd) {
	m.spamMenuOpen = true
	m.spamMenuCopying = false
	m.spamMenuCursor = 0
	return m, nil
}

// kSpamMenu drives the F5 dialog: up/down move, Enter executes, Esc/q close
// -- or, on the page of inboxes, go back to the actions; F5 closes either.
func (m *tuiModel) kSpamMenu(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	items := m.spamMenuItems()
	switch k.String() {
	case "up", "k":
		m.spamMenuCursor--
		if m.spamMenuCursor < 0 {
			m.spamMenuCursor = len(items) - 1
		}
	case "down", "j":
		m.spamMenuCursor++
		if m.spamMenuCursor >= len(items) {
			m.spamMenuCursor = 0
		}
	case "enter":
		return m.executeSpamMenu()
	case "esc", "q":
		if m.spamMenuCopying {
			m.spamMenuCopying = false
			m.spamMenuCursor = max(0, len(m.spamMenuItems())-1)
			return m, nil
		}
		m.closeSpamMenu()
	case "f5":
		m.closeSpamMenu()
	}
	return m, nil
}

func (m *tuiModel) executeSpamMenu() (tea.Model, tea.Cmd) {
	items := m.spamMenuItems()
	if m.spamMenuCursor < 0 || m.spamMenuCursor >= len(items) {
		return m, nil
	}
	choice := items[m.spamMenuCursor]
	if choice.kind == spamMenuKindCopyChooser {
		m.spamMenuCopying = true
		m.spamMenuCursor = 0
		return m, nil
	}
	m.closeSpamMenu()
	switch choice.kind {
	case spamMenuKindSpam:
		return m.spamCurrentMessage()
	case spamMenuKindUnspam:
		return m.unspamCurrentEmail()
	case spamMenuKindFlush:
		return m.moveAllSpam()
	case spamMenuKindCopyToInbox:
		return m.copyCurrentToAccountInbox(choice.account)
	case spamMenuKindCopyToOwnInbox:
		return m.copyCurrentToOwnInbox()
	}
	return m, nil
}

func (m *tuiModel) copyCurrentToAccountInbox(accountName string) (tea.Model, tea.Cmd) {
	targetID := m.currentEmailID()
	if targetID == "" {
		return m, nil
	}
	if (m.Config() != nil && m.Config().ReadOnly) || (m.cfg != nil && m.cfg.ReadOnly) {
		return m, m.showReadOnlyWould("copy", 1, accountName+" Inbox")
	}
	if m.isDryRun() {
		return m, m.showReadOnlyWould("copy", 1, accountName+" Inbox")
	}
	acc, err := cfg_g.Lookup(m.getAccounts(), accountName)
	if err != nil {
		m.err = err
		m.showError = true
		return m, nil
	}
	if acc.ReadOnly {
		m.err = fmt.Errorf("account %s is read-only; nothing can be copied into it", acc.Name)
		m.showError = true
		return m, nil
	}
	plan := m.planAction([]email.ID{targetID}, m.currentF)
	destLabel := acc.GetDisplayName() + " Inbox"
	m.showLoad = loadCopyingAccount
	m.loadEscNoted = false
	return m, func() tea.Msg {
		src, err := m.targetClient(plan, targetID)
		if err != nil {
			return accountCopyDoneMsg{dest: destLabel, err: err}
		}
		dst, err := m.clientForAccountName(src, acc.Name)
		if err != nil {
			return accountCopyDoneMsg{dest: destLabel, err: err}
		}
		dest := dst.InboxFolder()
		if acc.IsFolderReadOnly(dest.String()) {
			return accountCopyDoneMsg{dest: destLabel, err: fmt.Errorf("%s:%s is locked read-only; nothing can be copied into it", acc.Name, dest)}
		}
		copied, existed, err := m.bk.transfer().CopyAcross(src, dst, []email.ID{targetID}, dest)
		return accountCopyDoneMsg{dest: destLabel, copied: len(copied), existed: existed, err: err}
	}
}

func (m *tuiModel) handleAccountCopyDone(msg accountCopyDoneMsg) (tea.Model, tea.Cmd) {
	// Only this copy's own notice: a copy within the account puts none up,
	// and a fetch's notice must not vanish when it lands.
	if m.showLoad == loadCopyingAccount {
		m.showLoad = ""
		m.loadEscNoted = false
	}
	if msg.err != nil {
		m.err = fmt.Errorf("copy to %s: %w", msg.dest, msg.err)
		m.showError = true
		return m, nil
	}
	// A notice, not saveStatus: the list and message views never draw
	// saveStatus, so a copy that landed looked as if nothing had happened.
	if msg.copied == 0 && msg.existed > 0 {
		return m, m.showNotice("Already in " + msg.dest + "; nothing copied")
	}
	cmd := m.showNotice("Copied message to " + msg.dest)
	if msg.copied > 0 {
		return m, m.withFolderRefresh(cmd)
	}
	return m, cmd
}

// spamCurrentMessage trains the current message as spam and records it as
// [SPAM] locally, without moving it. The badge appears in place; a later
// "move all [SPAM]" relocates every such message in one pass.
func (m *tuiModel) spamCurrentMessage() (tea.Model, tea.Cmd) {
	targetID := m.currentEmailID()
	if targetID == "" {
		return m, nil
	}
	if m.isReadOnly() {
		return m, m.showReadOnlyWould("mark as spam", 1, "")
	}
	client := m.client
	if client == nil || client.Config() == nil {
		m.err = fmt.Errorf("mail client not configured")
		m.showError = true
		return m, nil
	}
	m.setSpamBadge(targetID, true)
	rep := report.Or(m.rep)
	cfg := client.Config()
	m.saveStatus = "Learned as spam; marked [SPAM]"
	m.saveStatusTime = time.Now()
	return m, func() tea.Msg {
		_, err := spam.ClassifyAsSpam(rep, client, cfg, string(targetID))
		return spamClassifiedMsg{id: targetID, err: err}
	}
}

// setSpamBadge sets the [SPAM] flag on a message in both the raw and the
// displayed lists.
func (m *tuiModel) setSpamBadge(id email.ID, on bool) {
	for i, e := range m.rawEmails {
		if e.ID == id {
			m.rawEmails[i].IsSpam = on
		}
	}
	for i, e := range m.emails {
		if e.ID == id {
			m.emails[i].IsSpam = on
		}
	}
}

// spamIDs returns the IDs of every message in the current folder carrying the
// [SPAM] classification, in list order so the move is deterministic. It is the
// set "Move all [SPAM]" acts on; there is no session-level marking.
func (m *tuiModel) spamIDs() []email.ID {
	var ids []email.ID
	for _, e := range m.rawEmails {
		if e.IsSpam {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

func (m *tuiModel) spamCount() int {
	return len(m.spamIDs())
}

// moveAllSpam relocates every [SPAM]-classified message in the current folder
// to the spam folder. Bogofilter has already learned them, so this only moves.
func (m *tuiModel) moveAllSpam() (tea.Model, tea.Cmd) {
	ids := m.spamIDs()
	if len(ids) == 0 {
		m.saveStatus = "No [SPAM] messages in this folder"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	if m.isReadOnly() {
		return m, m.showReadOnlyWould("move", len(ids), "Spam")
	}
	if m.client == nil || m.client.Config() == nil {
		m.err = fmt.Errorf("mail client not configured")
		m.showError = true
		return m, nil
	}
	m.showLoad = loadMovingSpam
	m.loadEscNoted = false
	m.saveStatus = fmt.Sprintf("Moving %d [SPAM] message(s) to Spam...", len(ids))
	m.saveStatusTime = time.Now()

	client := m.client
	rep := report.Or(m.rep)
	return m, func() tea.Msg {
		cfg := client.Config()
		failed := map[email.ID]error{}
		for _, id := range ids {
			ok, err := msg.Exists(cfg.AccountCache, id)
			if err == nil && !ok {
				err = fmt.Errorf("message %s is not in the local cache", id)
			}
			if err == nil {
				err = spam.MoveToSpamByID(rep, client, cfg, string(id))
			}
			if err != nil {
				slog.Warn("moveAllSpam: move failed", slog.String("id", string(id)), slog.Any("error", err))
				failed[id] = err
			}
		}
		return markedSpamDoneMsg{ids: ids, failed: failed}
	}
}

// renderSpamMenu draws the F5 dialog over a grayed-out screen. Each entry is
// on its own line; the selected one carries a "▶ " marker and the flush entry
// shows how many messages are currently marked.
func renderSpamMenu(m *tuiModel) string {
	items := m.spamMenuItems()
	dialogWidth := min(76, max(20, m.width-4))
	if m.width > 0 && dialogWidth > m.width {
		dialogWidth = m.width
	}
	inner := max(10, dialogWidth-4) // accounting for Padding(1, 2)

	var content strings.Builder
	content.WriteString("\n")
	content.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffaa00")).
		Width(inner).Align(lipgloss.Center).Render(spamMenuTitle(m.spamMenuCopying)))
	content.WriteString("\n\n")

	for i, item := range items {
		marked := ""
		if item.kind == spamMenuKindFlush {
			marked = fmt.Sprintf("  (%d [SPAM])", m.spamCount())
		}
		if i == m.spamMenuCursor {
			content.WriteString(rowZone(frameSpam, i, 0, lipgloss.NewStyle().
				Foreground(lipgloss.Color("#55ff55")).Bold(true).
				Render(" ▶ "+item.label+marked)))
			content.WriteString("\n")
		} else {
			content.WriteString(rowZone(frameSpam, i, 0, lipgloss.NewStyle().
				Foreground(lipgloss.Color("#cccccc")).
				Render("   "+item.label+marked)))
			content.WriteString("\n")
		}
	}

	content.WriteString("\n")
	content.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("#888888")).
		Render(spamMenuFooter(m.spamMenuCopying)))

	dialogBox := lipgloss.NewStyle().
		Background(lipgloss.Color("#16162a")).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("#ffaa00")).
		Padding(1, 2).
		Width(dialogWidth).
		Render(content.String())

	return renderDimmedOverlay(m.width, m.height, m.renderBaseForOverlay(), dialogBox)
}

func spamMenuTitle(copying bool) string {
	if copying {
		return "COPY MESSAGE TO INBOX"
	}
	return "MESSAGE ACTIONS"
}

func spamMenuFooter(copying bool) string {
	if copying {
		return markHints("  Enter: copy    ↑/↓: select    Esc: back", hint{"Enter: copy", "enter"}, hint{"Esc: back", "esc"})
	}
	return markHints("  Enter: run    ↑/↓: select    Esc: close", hint{"Enter: run", "enter"}, hint{"Esc: close", "esc"})
}
