package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/sarielhp/feral/terminal"
)

// Turning encryption on takes back the guess made from the body, and an
// answer the model was still writing: a subject is sent in the clear.
func TestReview3_EncryptingDropsTheAutomaticSubject(t *testing.T) {
	server, _ := subjectLLM(t, "The merger closes on Friday", 0)
	m, _ := composeWithoutSubject(t, server.URL)
	cmd := m.autoSubject()
	if m.compose.Subject == "" {
		t.Fatal("no guess to take back")
	}
	m.compose.Encrypt = true
	if !m.dropAutomaticSubject() || m.compose.Subject != "" {
		t.Errorf("subject = %q, want none once encrypted", m.compose.Subject)
	}
	m.handleSubjectSuggested(subjectReply(t, cmd))
	if m.compose.Subject != "" {
		t.Errorf("the model's late answer became the subject %q", m.compose.Subject)
	}
	m.compose.Subject = "typed"
	if m.dropAutomaticSubject() || m.compose.Subject != "typed" {
		t.Errorf("a typed subject was dropped: %q", m.compose.Subject)
	}
}

// An answer about a body since rewritten is not this message's subject.
func TestReview3_AnswerAboutTheOldBodyIsDropped(t *testing.T) {
	server, _ := subjectLLM(t, "About body A", 0)
	m, _ := composeWithoutSubject(t, server.URL)
	old := subjectReply(t, m.autoSubject())
	m.compose.Body = "Completely different topic B here, which is long enough to be guessed from."
	next := m.autoSubject()
	if next == nil {
		t.Fatal("the new body was not asked about")
	}
	m.handleSubjectSuggested(old)
	if m.compose.Subject == "About body A" || !m.compose.suggestingSubject {
		t.Errorf("subject = %q, suggesting = %v; the old answer was taken", m.compose.Subject, m.compose.suggestingSubject)
	}
	m.handleSubjectSuggested(subjectReply(t, next))
	if m.compose.Subject != "About body A" || m.compose.suggestingSubject {
		t.Errorf("subject = %q; the current answer was not taken", m.compose.Subject)
	}
}

// The confirmation shows the subject however many recipients there are.
func TestReview3_SendConfirmShowsTheSubjectUnderManyRecipients(t *testing.T) {
	m, _ := composeWithoutSubject(t, "")
	m.width, m.height = 80, 24
	var to []string
	for i := range 40 {
		to = append(to, fmt.Sprintf("person%d@example.com", i))
	}
	m.compose.To = strings.Join(to, ", ")
	m.setGuessedSubject("Quarterly numbers")
	out := ansi.Strip(renderSendConfirmDialog(m))
	for _, want := range []string{"Subject (guessed): Quarterly numbers", "1 attachment(s)", "person0@example.com", "+36 more"} {
		if !strings.Contains(out, want) {
			t.Errorf("the confirmation does not show %q:\n%s", want, out)
		}
	}
}

// What is typed in a field longer than its row stays on screen, wherever the
// cursor is, and the row keeps its width.
func TestReview3_LongFieldShowsItsCursor(t *testing.T) {
	text := strings.Repeat("someone@example.com, ", 8) + "ZED"
	n := len([]rune(text))
	for _, back := range []int{0, 1, 40, n - 1, n} {
		plain := ansi.Strip(renderFieldWithin(text, lineCursor{Back: back}, lipgloss.NewStyle(), 40))
		if got := terminal.Cells(plain); got > 40 {
			t.Errorf("back %d: %d cells, want at most 40", back, got)
		}
		before := []rune(text)[:n-back]
		if near := string(before[max(0, len(before)-8):]); !strings.Contains(plain, near) {
			t.Errorf("back %d: %q, want %q before the cursor", back, plain, near)
		}
	}
	m, _ := composeWithoutSubject(t, "")
	m.compose.FieldEditing, m.compose.FieldInput = fieldTo, text
	if row := ansi.Strip(renderComposeHeaderFields(m, 76)[1]); !strings.Contains(row, "ZED█") {
		t.Errorf("the To row hides what is typed: %q", row)
	}
}

// A click may not open the send dialog over the reply-draft prompt, which
// would keep taking the keys unseen.
func TestReview3_NoClickThroughTheReplyDraftPrompt(t *testing.T) {
	m, _ := composeWithoutSubject(t, "")
	if !m.composeScreenShowing() {
		t.Fatal("the compose screen should be showing")
	}
	m.inReplyDraftPrompt = true
	if m.composeScreenShowing() {
		t.Error("clicks reach the review screen under the reply-draft prompt")
	}
	m.inReplyDraftPrompt, m.compose.draftingReply = false, true
	if m.composeScreenShowing() {
		t.Error("clicks reach the review screen while a reply is being drafted")
	}
}

// The mouse's Back button leaves an open dialog where it is: the folder it
// asked about must still be the one shown when it is answered.
func TestReview3_MouseBackDoesNothingUnderADialog(t *testing.T) {
	b := undoFixture(t, "jmap")
	if !b.m.canMoveInHistory() {
		t.Fatal("the plain list should allow Back")
	}
	b.m.removeConfirm = &removeConfirmation{}
	if b.m.canMoveInHistory() {
		t.Errorf("Back moves under the %s screen", b.m.keyScreen())
	}
	b.m.removeConfirm = nil
	b.m.inSnoozePrompt = true
	if b.m.canMoveInHistory() {
		t.Errorf("Back moves under the %s screen", b.m.keyScreen())
	}
}

// Send later fills an empty subject as y does, and its prompt shows it or
// says what is missing.
func TestReview3_SendLaterShowsWhatWillBeSent(t *testing.T) {
	m, _ := composeWithoutSubject(t, "")
	m.compose.Body = "The room for the seminar changed to B12 this week."
	m.handleComposeKey(tea.KeyMsg{Type: tea.KeyCtrlY})
	if !m.inSendLaterPrompt || m.compose.Subject == "" {
		t.Fatalf("prompt open = %v (%v), subject = %q", m.inSendLaterPrompt, m.err, m.compose.Subject)
	}
	prompt := func() string { return ansi.Strip(strings.Join(renderSendLaterPromptLines(m, 80), "\n")) }
	if out := prompt(); !strings.Contains(out, "Subject (guessed): The room") {
		t.Errorf("the prompt hides the guess:\n%s", out)
	}
	m.compose.Subject, m.compose.SubjectGenerated = "", false
	if out := prompt(); !strings.Contains(out, "Subject is empty!") {
		t.Errorf("the prompt does not warn:\n%s", out)
	}
}

// The same through the key itself, with a real key in the keyring.
func TestReview3_PressingEncryptClearsTheGuess(t *testing.T) {
	tuiGpgKeyring(t)
	m, _ := composeWithoutSubject(t, "")
	m.setGuessedSubject("The merger closes on Friday")
	m.handleComposeKey(key("P"))
	if !m.compose.Encrypt || m.compose.Subject != "" {
		t.Errorf("encrypt = %v, subject = %q; want it encrypted with no subject", m.compose.Encrypt, m.compose.Subject)
	}
	if !strings.Contains(m.saveStatus, "subject was removed") {
		t.Errorf("status = %q does not say so", m.saveStatus)
	}
}
