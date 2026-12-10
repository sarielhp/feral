package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/related"
)

// loadConversation is the busy notice of a conversation build. It is not
// a fetch (see busyFetching), so the notice is modal: keys that act on
// the hidden list stay blocked, and Esc cancels the build's context
// rather than merely hiding the notice.
const loadConversation = "Building conversation... (Esc to cancel)"

// cancelledOutcome records on the status line that background work running
// under a busy notice was cancelled with Esc, as a fact rather than an
// error: the conversation build and the attachment finder's fetch share it.
func cancelledOutcome(m *tuiModel, text string) {
	m.saveStatus = text
	m.saveStatusTime = time.Now()
}

// conversationDoneMsg reports a finished build. gen is the model's
// convGen when the build started: a build Esc cancelled bumps the
// generation, so its late reply opens nothing.
type conversationDoneMsg struct {
	gen    uint64
	result related.Result
	err    error
	// client is the account the build ran on, captured when it started.
	client mailclient.MailClient
}

// openConversation builds the conversation around the current message
// from the account's local cache, unioned with the server's candidates
// when the current client can ask for them, and opens it as a saved
// result set. It
// runs under --read-only and --dry-run: it reads, and saving the result
// set is caching. With no account cache selected there is nothing to
// read, and the status line says so.
func (m *tuiModel) openConversation() (tea.Model, tea.Cmd) {
	id := m.currentEmailID()
	if id == "" {
		return m, nil
	}
	seed := m.findEmailByID(id)
	if seed == nil {
		return m, nil
	}
	client, cfg, err := m.seedAccount(seed)
	if err != nil {
		m.err = fmt.Errorf("cannot build conversation: %w", err)
		m.showError = true
		return m, nil
	}
	if cfg == nil || cfg.AccountCache.IsZero() {
		m.saveStatus = "No account cache selected; the conversation view is built from the local cache"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	if m.convCancel != nil {
		return m, nil // a build is already on screen; the busy notice blocks the key anyway
	}
	ops := m.bk.conversation()
	seedCopy := *seed
	m.convGen++
	gen := m.convGen
	ctx, cancel := context.WithCancel(context.Background())
	m.convCancel = cancel
	m.showLoad = loadConversation
	m.showError = false
	m.err = nil
	return m, func() tea.Msg {
		res, err := buildConversation(ctx, ops, cfg, client, &seedCopy)
		return conversationDoneMsg{gen: gen, result: res, err: err, client: client}
	}
}

// clientConversationOps is the richer form of ConversationOps: a builder
// that takes the client the TUI is already driving, so the server
// candidates are asked through the same decorated client (read-only
// included) the list is showing. Implementations that can use the
// client satisfy it; the TUI type-asserts, and falls back to plain
// ConversationOps for those that cannot.
type clientConversationOps interface {
	ConversationWithClient(ctx context.Context, cfg *cfg_g.Config, client mailclient.MailClient, seed *email.Email) (related.Result, error)
}

func buildConversation(ctx context.Context, ops ConversationOps, cfg *cfg_g.Config, client mailclient.MailClient, seed *email.Email) (related.Result, error) {
	if cw, ok := ops.(clientConversationOps); ok {
		return cw.ConversationWithClient(ctx, cfg, client, seed)
	}
	return ops.Conversation(ctx, cfg, seed)
}

// cancelConversation abandons the build in flight: its context is
// cancelled, the generation moves on so the reply it still sends opens
// nothing, and the status line says the build was cancelled.
func (m *tuiModel) cancelConversation() {
	if m.convCancel != nil {
		m.convCancel()
		m.convCancel = nil
	}
	m.convGen++
	m.saveStatus = "Conversation cancelled."
	m.saveStatusTime = time.Now()
}

// handleConversationDone opens a built conversation through the saved
// set path, oldest first with the cursor on the newest message. A build
// for a stale generation (Esc cancelled it), a failure and a build that
// finished on another account open nothing and say why.
func (m *tuiModel) handleConversationDone(msg conversationDoneMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.convGen {
		return m, nil
	}
	m.convCancel = nil
	m.showLoad = ""
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) {
			cancelledOutcome(m, "Conversation cancelled.")
			return m, nil
		}
		m.err = fmt.Errorf("cannot build conversation: %w", msg.err)
		m.showError = true
		return m, nil
	}
	if msg.client != nil && !sameAccount(msg.client, m.client) {
		m.saveStatus = fmt.Sprintf("Conversation %q built on %s; switch back to view it", msg.result.Name, accountLabel(msg.client))
		m.saveStatusTime = time.Now()
		return m, nil
	}
	// V pressed in a message opens its conversation as a list. A server
	// warning rides along: opening the saved set is async and its loaded
	// status would otherwise replace the warning with a message count.
	m.convWarning = msg.result.Warning
	m.showList()
	return m.openVirtualMailboxAt(msg.result.Name, true)
}
