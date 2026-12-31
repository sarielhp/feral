package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/llm"

	tea "github.com/charmbracelet/bubbletea"
)

// An empty subject is never waited for. It is guessed from the draft at
// once (email.GuessSubject), which sends nothing anywhere; when a model is
// configured and may be asked, it is asked in the background, and its line
// replaces the guess when it lands -- unless the user has typed a subject
// meanwhile, or the message is already on its way. Nothing blocks on the
// model: a send never waits for it.

// subjectSuggestTimeout bounds a background request, so a model that never
// answers does not keep the "asking" mark up for the rest of the session.
const subjectSuggestTimeout = 45 * time.Second

// subjectSuggestedMsg carries the model's subject line for a compose session,
// or why it could not write one.
type subjectSuggestedMsg struct {
	session string
	request int
	subject string
	err     error
}

// subjectSuggestionRefusal is why the model may not be asked now, or ""
// when it may: under --read-only or --dry-run the message would be sent to
// the LLM endpoint, which a read-only session never does -- the gate the
// thread summary and the reply draft already apply. Nor is it asked about a
// message to be encrypted, whose text the user means nobody else to read.
func (m *tuiModel) subjectSuggestionRefusal() string {
	if m.isDryRun() {
		return "--dry-run: would send this message to the LLM to write a subject; nothing sent"
	}
	if m.sessionReadOnly() || m.isAccountReadOnly() {
		return "subject generation refused under --read-only: the message would be sent to the LLM endpoint"
	}
	if m.compose != nil && m.compose.Encrypt {
		return "the LLM is not asked about an encrypted message"
	}
	if m.compose != nil && m.accountRefusesChanges(m.compose.AccountName) {
		return "subject generation refused: the sending account is read-only and the message would be sent to the LLM endpoint"
	}
	return ""
}

func (m *tuiModel) subjectConfig() *cfg_g.Config {
	if cfg := m.Config(); cfg != nil {
		return cfg
	}
	return m.cfg
}

// canSuggestSubject reports whether the model may be asked for a subject:
// the config has one, the session may send it the draft, and there is a
// body or an attachment to write it from.
func (m *tuiModel) canSuggestSubject() bool {
	if m.compose == nil || m.subjectSuggestionRefusal() != "" {
		return false
	}
	cfg := m.subjectConfig()
	if cfg == nil || !cfg.LLM.IsAutoSubjectEnabled() {
		return false
	}
	return strings.TrimSpace(m.compose.Body) != "" || len(m.compose.Attachments) > 0
}

// subjectIsAutomatic reports whether the subject is one feral may replace:
// empty, or written by feral (guessed or by the model) and not since typed.
func (m *tuiModel) subjectIsAutomatic() bool {
	return strings.TrimSpace(m.compose.Subject) == "" || m.compose.SubjectGenerated
}

// autoSubject fills the subject after the draft changed: guessed now, and
// the model asked in the background when it may be. A subject the user
// typed is kept. An encrypted message gets no automatic subject at all: the
// subject is a header PGP leaves in the clear (F4, asked for, still fills
// one). It returns the background request, or nil.
func (m *tuiModel) autoSubject() tea.Cmd {
	if m.compose == nil || m.compose.Encrypt || !m.subjectIsAutomatic() {
		return nil
	}
	cfg := m.subjectConfig()
	if cfg == nil || !cfg.LLM.AutoSubjectWanted() {
		return nil
	}
	if guess := m.guessSubject(); guess != "" {
		m.setGuessedSubject(guess)
	}
	return m.askModelForSubject()
}

// askModelForSubject starts the background request, or returns nil when the
// model may not be asked or a request for this same draft is already out (its
// reply will do). A request about an older body is superseded: its reply is
// recognised by its number and dropped.
func (m *tuiModel) askModelForSubject() tea.Cmd {
	if !m.canSuggestSubject() {
		return nil
	}
	llmCfg := m.subjectConfig().LLM
	session := m.composeSession()
	draft := llm.SubjectDraft{
		To:          m.compose.To,
		Body:        m.compose.Body,
		Attachments: attachmentNames(m.compose.Attachments),
	}
	asked := draft.Body + "\x00" + strings.Join(draft.Attachments, "\x00")
	if m.compose.suggestingSubject && m.compose.subjectAsked == asked {
		return nil
	}
	m.compose.suggestingSubject = true
	m.compose.subjectAsked = asked
	m.compose.subjectRequest++
	request := m.compose.subjectRequest
	// The goroutine uses only what it captured: the session is how a reply
	// that lands after the draft was closed or switched is told apart.
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), subjectSuggestTimeout)
		defer cancel()
		subject, err := llm.SuggestSubject(ctx, llmCfg, draft)
		return subjectSuggestedMsg{session: session, request: request, subject: subject, err: err}
	}
}

// handleSubjectSuggested puts the model's line in place of an automatic
// subject. A reply for another draft or an earlier form of this one, one that
// lands after the send began,
// or one for a subject the user has typed since, changes nothing. A failure
// is a status line: the guess, if there is one, stays.
func (m *tuiModel) handleSubjectSuggested(msg subjectSuggestedMsg) (tea.Model, tea.Cmd) {
	if m.compose == nil || !m.compose.suggestingSubject || m.compose.MessageID != msg.session {
		return m, nil
	}
	if msg.request != m.compose.subjectRequest {
		return m, nil
	}
	m.compose.suggestingSubject = false
	if m.compose.sending || !m.subjectIsAutomatic() {
		return m, nil
	}
	m.saveStatusTime = time.Now()
	if msg.err != nil {
		m.saveStatus = fmt.Sprintf("LLM subject generation failed: %v", msg.err)
		if m.compose.Subject != "" {
			m.saveStatus += "; keeping the guessed subject"
		}
		return m, nil
	}
	m.compose.Subject = msg.subject
	m.compose.SubjectGenerated = true
	m.compose.subjectGuessed = false
	m.saveStatus = "Subject written by the LLM"
	return m, m.saveAndSyncDraftCmd()
}

// dropAutomaticSubject takes back a subject feral wrote and any request for
// one, when encryption is turned on: the subject is a header PGP leaves in the
// clear, and one made from the body would show what the encryption hides. It
// reports whether there was a subject to take back. F4 still writes one.
func (m *tuiModel) dropAutomaticSubject() bool {
	m.compose.suggestingSubject = false
	m.compose.subjectRequest++ // an answer already on its way is not wanted
	if !m.compose.SubjectGenerated {
		return false
	}
	m.compose.Subject = ""
	m.compose.SubjectGenerated = false
	m.compose.subjectGuessed = false
	return true
}

// suggestSubjectOnRequest is F4: a subject guessed now, replacing a typed
// one because F4 asked, and the model asked in the background when it may
// be, whose line then replaces the guess.
func (m *tuiModel) suggestSubjectOnRequest() (tea.Model, tea.Cmd) {
	m.saveStatusTime = time.Now()
	guess := m.guessSubject()
	if guess != "" {
		m.setGuessedSubject(guess)
	}
	ask := m.askModelForSubject()
	switch {
	case ask != nil && guess != "":
		m.saveStatus = "Subject guessed from the message; asking the LLM for a better one"
	case ask != nil || m.compose.suggestingSubject:
		m.saveStatus = "Writing a subject with the LLM..."
	case guess == "":
		m.saveStatus = "Cannot suggest a subject: message has no body or attachments"
		return m, nil
	default:
		m.saveStatus = "Subject guessed from the message"
		if refusal := m.subjectSuggestionRefusal(); refusal != "" && m.llmSubjectConfigured() {
			m.saveStatus = refusal + "; guessed one from the message instead"
		}
	}
	return m, tea.Batch(m.saveAndSyncDraftCmd(), ask)
}

// sendSubjectFill fills an empty subject at send: guessed at once, the
// model asked in the background, and the send held for the confirmation
// that shows the subject. It reports whether it filled one.
func (m *tuiModel) sendSubjectFill() (tea.Cmd, bool) {
	cmd := m.autoSubject()
	if strings.TrimSpace(m.compose.Subject) == "" {
		// Nothing to show: the send warns instead, and a request started
		// just now is not run, so it must not stay marked as pending.
		if cmd != nil {
			m.compose.suggestingSubject = false
		}
		return nil, false
	}
	m.compose.SendConfirm = true
	return tea.Batch(m.saveAndSyncDraftCmd(), cmd), true
}

// llmSubjectConfigured reports whether the config has the model write
// subjects, whether or not this session may ask it.
func (m *tuiModel) llmSubjectConfigured() bool {
	cfg := m.subjectConfig()
	return cfg != nil && cfg.LLM.IsAutoSubjectEnabled()
}

func (m *tuiModel) guessSubject() string {
	return email.GuessSubject(m.compose.Body, attachmentNames(m.compose.Attachments))
}

func (m *tuiModel) setGuessedSubject(subject string) {
	m.compose.Subject = subject
	m.compose.SubjectGenerated = true
	m.compose.subjectGuessed = true
}

// emptyFieldsReason names what the send would go out without; empty when
// nothing is missing.
func emptyFieldsReason(emptySubject, emptyBody bool) string {
	switch {
	case emptySubject && emptyBody:
		return "Both Subject and Message Body are empty!"
	case emptySubject:
		return "Subject is empty!"
	case emptyBody:
		return "Message Body is empty!"
	}
	return ""
}

func attachmentNames(atts []email.Attachment) []string {
	names := make([]string, 0, len(atts))
	for _, a := range atts {
		if a.Filename != "" {
			names = append(names, a.Filename)
		}
	}
	return names
}
