package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/inboxage"
	"github.com/sarielhp/feral/mailclient"
)

// relayCheckInterval is how often the TUI checks its relay accounts -- those
// with inbox_max_age -- for mail left in their inbox. It runs its own check
// rather than relying on the watcher, which may be off (--no-watch) or
// running in another process that holds the watch lock and cannot reach this
// screen.
const relayCheckInterval = 2 * time.Minute

// relayState is the TUI's view of its relay accounts. The client cache is
// touched only by the one check in flight, never by Update.
type relayState struct {
	checking  bool
	lastCheck time.Time
	// alerts is one line per relay that has stayed stale or uncheckable
	// for at least inboxage.AlertGrace; empty when every relay is drained
	// or has not been wrong long enough to announce.
	alerts []string
	// badSince is the time of the first not-OK check in a relay's current
	// unbroken run, measured to the status message that reported it. An
	// OK status deletes the entry, as does a relay that no longer appears
	// in the statuses.
	badSince map[string]time.Time
	clients  map[string]mailclient.MailClient
}

// relayStatusMsg carries one round of relay checks back to Update.
type relayStatusMsg struct {
	at       time.Time
	statuses []inboxage.Status
}

// relayCheckDue reports whether a relay check should start now.
func (m *tuiModel) relayCheckDue(now time.Time) bool {
	if m.relay.checking || m.bk == nil || m.relayConfig() == nil {
		return false
	}
	if len(inboxage.Relays(m.relayConfig().Accounts)) == 0 {
		return false
	}
	return m.relay.lastCheck.IsZero() || now.Sub(m.relay.lastCheck) >= relayCheckInterval
}

// relayConfig is the session's configuration, which lists every account.
func (m *tuiModel) relayConfig() *cfg_g.Config {
	if m.cfg != nil {
		return m.cfg
	}
	return m.Config()
}

// startRelayCheck checks every relay account off the update loop.
func (m *tuiModel) startRelayCheck(now time.Time) tea.Cmd {
	m.relay.checking = true
	m.relay.lastCheck = now
	if m.relay.clients == nil {
		m.relay.clients = map[string]mailclient.MailClient{}
	}
	// A copy, as startTuiWatch takes: the check reads it off the update loop,
	// which may switch accounts meanwhile.
	snapshot := *m.relayConfig()
	snapshot.Accounts = slices.Clone(snapshot.Accounts)
	cfg := &snapshot
	relays := inboxage.Relays(cfg.Accounts)
	clients, provider := m.relay.clients, m.bk.clients()
	return func() tea.Msg {
		out := relayStatusMsg{at: time.Now()}
		for _, acc := range relays {
			out.statuses = append(out.statuses, checkOneRelay(provider, clients, cfg, acc))
		}
		return out
	}
}

// checkOneRelay checks one relay on a client kept between checks, dropping
// the client when the check fails so a renewed sign-in takes effect.
func checkOneRelay(provider ClientProvider, clients map[string]mailclient.MailClient,
	cfg *cfg_g.Config, acc cfg_acc.AccountConfig) inboxage.Status {
	client, ok := clients[acc.Name]
	if !ok {
		c, err := provider.ForAccount(cfg, acc)
		if err != nil {
			return inboxage.Status{Account: acc.Name, Err: err}
		}
		client = c
		clients[acc.Name] = c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st := inboxage.Check(ctx, client, acc, time.Now())
	if st.Err != nil {
		delete(clients, acc.Name)
	}
	return st
}

func (m *tuiModel) handleRelayStatus(msg relayStatusMsg) (tea.Model, tea.Cmd) {
	m.relay.checking = false
	m.relay.alerts = m.relay.alerts[:0]
	if m.relay.badSince == nil {
		m.relay.badSince = map[string]time.Time{}
	}
	seen := map[string]bool{}
	for _, st := range msg.statuses {
		seen[st.Account] = true
		if st.OK() {
			delete(m.relay.badSince, st.Account)
			continue
		}
		since, bad := m.relay.badSince[st.Account]
		if !bad {
			m.relay.badSince[st.Account] = msg.at
			since = msg.at
		}
		if msg.at.Sub(since) >= inboxage.AlertGrace {
			m.relay.alerts = append(m.relay.alerts, st.Summary(msg.at))
		}
	}
	for account := range m.relay.badSince {
		if !seen[account] {
			delete(m.relay.badSince, account)
		}
	}
	return m, nil
}

// errorBannerRows is the row the error banner takes under a screen drawn in
// its own frame: the layer wraps it with withErrorBanner, so the screen itself
// leaves room for that row.
func (m *tuiModel) errorBannerRows() int {
	if m.showError {
		return 1
	}
	return 0
}

// bannerLines is how many rows the banners under the screen take, which every
// layout subtracts from the height it gives the list or the message.
func (m *tuiModel) bannerLines() int {
	n := 0
	if m.bottomLineVisible() {
		n++
	}
	if m.showError {
		n++
	}
	if len(m.relay.alerts) > 0 {
		n++
	}
	return n
}

// undoSpamVisible reports whether the undo-spam banner is still showing.
func (m *tuiModel) undoSpamVisible() bool {
	return m.undoSpamBanner != "" && time.Since(m.lastSpammedTime) < undoSpamTTL
}

// transientLine is the short-lived line drawn over the bottom line or the
// last content row while one shows: the undo-spam banner when it is up,
// else a notice, else a fresh saveStatus. The list and message views drew
// only notices before, so every handler that set saveStatus was invisible
// there. A screen that already draws saveStatus itself (the attachment
// drawer) is left to draw it once.
func (m *tuiModel) transientLine() (string, bool) {
	if m.undoSpamVisible() {
		return renderUndoSpamBanner(m), true
	}
	if m.noticeVisible() {
		return renderNotice(m), true
	}
	if m.saveStatusFresh() && !(m.mode == modeIndex && m.attachmentDrawer && len(m.attachments) > 0) {
		return renderNoticeText(m, m.saveStatus, noticeInfo), true
	}
	return "", false
}

// withTransientLine draws the transient line over the last row of
// content, replacing that row: the line count never changes, so nothing
// on screen shifts while a notice shows.
func (m *tuiModel) withTransientLine(content string) string {
	line, ok := m.transientLine()
	if !ok {
		return content
	}
	lines := strings.Split(content, "\n")
	lines[len(lines)-1] = line
	return strings.Join(lines, "\n")
}

// withBanners appends the bottom line, the relay banner and the error
// banner to content, in that order: the bottom line is the list's own,
// the banners under it belong to the whole screen. A transient line
// (notice or undo-spam banner) takes no row of its own: in place of the
// key hints on the bottom line when there is one, and over the last
// content row otherwise -- either way above the relay and error banners,
// which keep their counted rows.
func (m *tuiModel) withBanners(content string) string {
	promptOpen := m.inTagPrefix || m.inMovePrompt
	switch {
	case m.bottomLineVisible() && !promptOpen:
		line, shown := m.transientLine()
		if !shown {
			line = m.renderBottomLine()
		}
		content += "\n" + line
	case m.bottomLineVisible():
		// The ; menu or the ;a prompt keeps the bottom line; a notice it
		// raised ("No destination given") shows on the row above it.
		content = m.withTransientLine(content) + "\n" + m.renderBottomLine()
	default:
		content = m.withTransientLine(content)
	}
	if len(m.relay.alerts) > 0 {
		content += "\n" + renderRelayBanner(m)
	}
	if m.showError {
		content += "\n" + renderErrorBanner(m)
	}
	return content
}

// renderRelayBanner is one line naming every relay whose inbox is not being
// emptied. It stays until a check finds the relay drained.
func renderRelayBanner(m *tuiModel) string {
	text := "⏳ " + strings.Join(m.relay.alerts, " | ")
	return lipgloss.NewStyle().
		Width(m.width).
		MaxWidth(m.width).
		MaxHeight(1).
		Foreground(lipgloss.Color("#000000")).
		Background(lipgloss.Color("#ffb300")).
		Bold(true).
		Render(text)
}

// withErrorBanner appends the error banner alone, for the screens drawn
// over the list; see banner in screen_layers.go.
func (m *tuiModel) withErrorBanner(content string) string {
	if m.showError {
		return content + "\n" + renderErrorBanner(m)
	}
	return content
}
