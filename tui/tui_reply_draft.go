package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/llm"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
)

// Drafting a reply with the LLM (Ctrl+R on the compose review screen
// of a reply): a one-line instruction, the thread as the thread
// summary reads it, and the model's answer inserted in the body above
// the quote, signed through email.SignBody. Nothing is sent: the
// draft is saved as any edit is, and the owner edits and sends it as
// usual. The thread goes to the LLM endpoint, so --read-only (and
// --dry-run, which implies it) refuses before anything is asked, as
// does an unconfigured LLM.

// replyDraftDoneMsg reports a finished draft request. gen is the
// model's replyDraftGen when it started: Esc cancels the context and
// bumps the generation, so a late reply inserts nothing. session is
// the compose session's Message-ID, told apart the same way the
// subject suggestion tells sessions apart.
type replyDraftDoneMsg struct {
	gen     uint64
	session string
	text    string
	err     error
}

// beginReplyDraft opens the instruction prompt. The refusals come
// first, before anything is asked, as beginSendLater refuses first.
func (m *tuiModel) beginReplyDraft() (tea.Model, tea.Cmd) {
	if refusal := m.replyDraftRefusal(); refusal != "" {
		m.err = errors.New(refusal)
		m.showError = true
		return m, nil
	}
	m.inReplyDraftPrompt = true
	m.replyDraftQuery = ""
	return m, nil
}

// replyDraftRefusal is why no reply may be drafted now, or "" when
// one may. --dry-run is first, as snooze checks it: it implies
// --read-only in a real run, whose refusal would not say what a dry
// run would have done.
func (m *tuiModel) replyDraftRefusal() string {
	if m.isDryRun() {
		return "--dry-run: would send this thread to the LLM and draft a reply; nothing drafted"
	}
	if m.sessionReadOnly() || m.isAccountReadOnly() || (m.compose != nil && m.accountRefusesChanges(m.compose.AccountName)) {
		return "reply draft refused under --read-only: the thread would be sent to the LLM endpoint"
	}
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	if cfg == nil || cfg.LLM.Endpoint == "" {
		return "LLM not configured. Run 'tools/setup_local_llm' or 'feral config set llm_endpoint <url>'"
	}
	if cfg.AccountCache.IsZero() {
		return "reply draft needs the account cache to read the thread from; no account cache selected"
	}
	if !m.isReplyCompose() {
		return "LLM reply draft is only for a reply: this compose session is not one"
	}
	if _, ok := m.replyDraftSeed(); !ok {
		return "reply draft needs the original message, which this account's cache does not hold"
	}
	return ""
}

// isReplyCompose reports whether the open session is a reply: it
// threads to an original (OriginalID, or the In-Reply-To a resumed
// draft kept), and is not a forward, whose template is the original
// sender's text, never a reply of the owner's.
func (m *tuiModel) isReplyCompose() bool {
	if m.compose == nil || m.compose.IsForward {
		return false
	}
	return m.compose.OriginalID != "" || strings.TrimSpace(m.compose.InReplyTo) != ""
}

// replyDraftSeed is the message the draft replies to, as related
// reads a seed: the listed original when the session knows its ID,
// else a seed carrying the threading headers a resumed draft kept --
// related then finds the cached originals naming them.
func (m *tuiModel) replyDraftSeed() (email.Email, bool) {
	if m.compose == nil {
		return email.Email{}, false
	}
	if m.compose.OriginalID != "" {
		if em := m.findEmailByID(m.compose.OriginalID); em != nil {
			return *em, true
		}
		return email.Email{ID: m.compose.OriginalID}, true
	}
	inReplyTo := strings.TrimSpace(m.compose.InReplyTo)
	if inReplyTo == "" {
		return email.Email{}, false
	}
	for i := range m.emails {
		if strings.EqualFold(string(m.emails[i].MessageID), inReplyTo) {
			return m.emails[i], true
		}
	}
	for i := range m.rawEmails {
		if strings.EqualFold(string(m.rawEmails[i].MessageID), inReplyTo) {
			return m.rawEmails[i], true
		}
	}
	return email.Email{
		MessageID:  email.HeaderID(inReplyTo),
		References: m.compose.References,
		InReplyTo:  inReplyTo,
	}, true
}

// composeReplyDraftKey gives k to what stands in front of the
// compose review screen's own keys for a reply draft: its
// instruction prompt, or the request in flight -- while that writes,
// every key is swallowed except Esc, which cancels its context.
func (m *tuiModel) composeReplyDraftKey(k tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	if m.inReplyDraftPrompt {
		model, cmd := m.kReplyDraftPrompt(k)
		return model, cmd, true
	}
	if m.compose == nil || !m.compose.draftingReply {
		return m, nil, false
	}
	if k.String() == "esc" {
		m.cancelReplyDraft()
	}
	return m, nil, true
}

func (m *tuiModel) kReplyDraftPrompt(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	return m.kLinePromptSubmit(k, &m.replyDraftQuery, &m.inReplyDraftPrompt, m.submitReplyDraft)
}

// submitReplyDraft starts the request under a busy line on the
// compose screen. Esc while it waits cancels its context (see
// handleComposeKey); the goroutine uses only what it captured.
func (m *tuiModel) submitReplyDraft(instruction string) (tea.Model, tea.Cmd) {
	if m.compose == nil {
		return m, nil
	}
	if refusal := m.replyDraftRefusal(); refusal != "" {
		m.err = errors.New(refusal)
		m.showError = true
		return m, nil
	}
	seed, ok := m.replyDraftSeed()
	if !ok {
		m.err = errors.New("reply draft needs the original message, which this account's cache does not hold")
		m.showError = true
		return m, nil
	}
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	client := m.client
	session := m.composeSession()
	m.replyDraftGen++
	gen := m.replyDraftGen
	ctx, cancel := context.WithTimeout(context.Background(), llmRequestTimeout)
	m.replyDraftCancel = cancel
	m.compose.draftingReply = true
	m.showError = false
	m.err = nil
	return m, func() tea.Msg {
		return runReplyDraft(ctx, client, cfg, &seed, instruction, session, gen)
	}
}

// runReplyDraft gathers the thread and asks the model for the reply.
// It runs on a tea.Cmd goroutine over only what it captured.
func runReplyDraft(ctx context.Context, client mailclient.MailClient, cfg *cfg_g.Config, seed *email.Email, instruction, session string, gen uint64) replyDraftDoneMsg {
	done := replyDraftDoneMsg{gen: gen, session: session}
	res, err := buildThread(ctx, client, cfg, seed)
	if err != nil {
		done.err = err
		return done
	}
	msgs, err := threadBodies(ctx, client, res)
	if err != nil {
		done.err = err
		return done
	}
	text, err := llm.DraftReply(ctx, cfg.LLM, msgs, instruction)
	done.text, done.err = text, err
	return done
}

// handleReplyDraftDone inserts a finished draft above the quote and
// saves the draft, as any edit does. A reply for a stale generation
// (Esc cancelled it) or another session inserts nothing.
func (m *tuiModel) handleReplyDraftDone(msg replyDraftDoneMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.replyDraftGen {
		return m, nil
	}
	m.replyDraftCancel = nil
	if m.compose == nil || m.compose.MessageID != msg.session {
		return m, nil
	}
	m.compose.draftingReply = false
	if errors.Is(msg.err, context.Canceled) {
		m.saveStatus = "Reply draft cancelled."
		m.saveStatusTime = time.Now()
		return m, nil
	}
	if msg.err != nil {
		m.saveStatus = fmt.Sprintf("LLM reply draft failed: %v", msg.err)
		m.saveStatusTime = time.Now()
		return m, nil
	}
	draft := strings.TrimSpace(email.SanitizeText(msg.text))
	if draft == "" {
		m.saveStatus = "LLM reply draft failed: the model returned an empty draft"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	m.compose.Body = insertLLMReplyDraft(m.compose.Body, draft, m.composeSignature(m.compose.AccountName))
	m.compose.Vp.SetContent(m.compose.Body)
	m.saveStatus = "Reply draft inserted above the quote; edit it as usual"
	m.saveStatusTime = time.Now()
	return m, m.saveAndSyncDraftCmd()
}

// cancelReplyDraft abandons the request in flight: its context is
// cancelled, so the HTTP call stops, and the generation moves on so
// a reply still landing inserts nothing.
func (m *tuiModel) cancelReplyDraft() {
	if m.replyDraftCancel != nil {
		m.replyDraftCancel()
		m.replyDraftCancel = nil
	}
	m.replyDraftGen++
	if m.compose != nil {
		m.compose.draftingReply = false
	}
	m.saveStatus = "Reply draft cancelled."
	m.saveStatusTime = time.Now()
}

// insertLLMReplyDraft puts draft in body as the owner's own text:
// above any text already written, above the signature, above the
// quoted original. Signing goes through email.SignBody, which signs
// a text carrying no delimiter once and never twice, so a body
// already signed -- the template's signature, a resumed draft, a
// draft inserted by an earlier run of this key -- keeps exactly one:
// when the signature block is already there it is kept whole, with
// the quote under it, and only the draft is new.
func insertLLMReplyDraft(body, draft, sig string) string {
	own, rest := email.SplitMessageAndQuotes(body)
	text := draft
	if typed := strings.TrimSpace(own); typed != "" {
		text = draft + "\n\n" + typed
	}
	if rest != "" && hasSignatureDelimiterHead(rest) {
		return text + "\n\n" + strings.TrimRight(rest, "\n") + "\n"
	}
	return email.SignBody(text, sig, rest)
}

// hasSignatureDelimiterHead reports whether s opens with a signature
// delimiter line ("-- " or an editor-stripped "--").
func hasSignatureDelimiterHead(s string) bool {
	first, _, _ := strings.Cut(s, "\n")
	return email.HasSignatureDelimiter(first)
}

// replyDraftPromptText is the prompt Ctrl+R asks with.
const replyDraftPromptText = "Draft a reply. Instruction (one line): "

// renderReplyDraftPromptLines draws the one-line instruction prompt
// and, like the send-later prompt, the typed text is what stays
// visible at a narrow width: the label gives way first.
func renderReplyDraftPromptLines(m *tuiModel, boxW int) []string {
	inner := max(10, boxW-2)
	query := m.replyDraftQuery + "█"
	label := " " + replyDraftPromptText
	if room := inner - terminal.Cells(query); room < len(label) {
		label = terminal.Truncate(label, max(1, room))
	}
	line := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffd700")).
		Background(lipgloss.Color("#331133")).Render(label + query)
	return []string{line}
}

// renderReplyDraftingLine is the busy line while the model writes.
func renderReplyDraftingLine(boxW int) string {
	text := terminal.Truncate(" Drafting a reply with the LLM... (Esc to cancel)", max(10, boxW-2))
	return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffd700")).
		Background(lipgloss.Color("#331133")).Render(text)
}
