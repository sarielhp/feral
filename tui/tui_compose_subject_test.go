package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"

	tea "github.com/charmbracelet/bubbletea"
)

// subjectLLM is a chat endpoint that answers every request with reply and
// records the user message it was sent; status 0 means 200.
func subjectLLM(t *testing.T, reply string, status int) (*httptest.Server, *string) {
	t.Helper()
	var userMsg string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Content string } `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, msg := range req.Messages {
			if msg.Role == "user" {
				userMsg = msg.Content
			}
		}
		if status != 0 {
			http.Error(w, "model not loaded", status)
			return
		}
		quoted, _ := json.Marshal(reply)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":` + string(quoted) + `}}]}`))
	}))
	t.Cleanup(server.Close)
	return server, &userMsg
}

// composeWithoutSubject is a draft with a body and an attachment but no
// subject, on a model whose LLM endpoint is url.
func composeWithoutSubject(t *testing.T, url string) (*tuiModel, *mailclient.MockMailClient) {
	t.Helper()
	m, mockClient, _ := setupTestComposeModel(t, false)
	m.cfg.LLM.Endpoint = url
	m.mode = modeCompose
	m.compose = &composeState{
		AccountName: "Personal",
		From:        "user@personal.com",
		To:          "alice@example.com",
		Body:        "Hi Alice, the Q3 numbers are attached.",
		Attachments: []email.Attachment{{Filename: "q3_budget.xlsx", ContentType: "application/octet-stream", Data: []byte("x")}},
	}
	return m, mockClient
}

// subjectReply runs cmd and its batches and returns the model's reply among
// the messages, failing when there is none.
func subjectReply(t *testing.T, cmd tea.Cmd) subjectSuggestedMsg {
	t.Helper()
	for _, msg := range runCmd(cmd) {
		if reply, ok := msg.(subjectSuggestedMsg); ok {
			return reply
		}
	}
	t.Fatal("no request to the model among the commands")
	return subjectSuggestedMsg{}
}

// An empty subject at send is guessed at once and shown for confirmation;
// the model works in the background, and its line replaces the guess while
// the confirmation is still open. Nothing waits for it.
func TestTUI_Compose_SendGuessesAtOnceAndTheModelReplacesTheGuess(t *testing.T) {
	server, userMsg := subjectLLM(t, `"Q3 budget numbers attached."`, 0)
	m, mockClient := composeWithoutSubject(t, server.URL)

	m2, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if m2.compose.Subject != "q3_budget.xlsx" || !m2.compose.subjectGuessed || !m2.compose.SendConfirm {
		t.Fatalf("subject=%q guessed=%v confirm=%v; want the guess shown for confirmation at once",
			m2.compose.Subject, m2.compose.subjectGuessed, m2.compose.SendConfirm)
	}
	if !m2.compose.suggestingSubject || m2.showLoad != "" {
		t.Fatalf("suggesting=%v load=%q; want the model asked in the background, nothing shown as busy",
			m2.compose.suggestingSubject, m2.showLoad)
	}
	reply := subjectReply(t, cmd)
	for _, want := range []string{"q3_budget.xlsx", "Q3 numbers are attached", "alice@example.com"} {
		if !strings.Contains(*userMsg, want) {
			t.Errorf("the model was not shown %q:\n%s", want, *userMsg)
		}
	}

	m3, _ := m2.Update(reply)
	m2 = m3.(*tuiModel)
	if m2.compose.Subject != "Q3 budget numbers attached" || m2.compose.subjectGuessed || m2.compose.suggestingSubject {
		t.Fatalf("subject=%q guessed=%v suggesting=%v; want the model's line in place of the guess",
			m2.compose.Subject, m2.compose.subjectGuessed, m2.compose.suggestingSubject)
	}
	if view := m2.renderComposeScreen(); !strings.Contains(view, "Subject (LLM): Q3 budget numbers attached") {
		t.Errorf("confirmation does not show the model's subject:\n%s", view)
	}
	if !m2.compose.SendConfirm || len(mockClient.SentRawEmails) != 0 {
		t.Fatalf("confirm=%v sent=%d; the reply must not send", m2.compose.SendConfirm, len(mockClient.SentRawEmails))
	}

	_, sendCmd := sendComposeKey(m2, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	runCmd(sendCmd)
	if len(mockClient.SentRawEmails) != 1 {
		t.Fatalf("sent %d messages; want 1", len(mockClient.SentRawEmails))
	}
	if raw := string(mockClient.SentRawEmails[0]); !strings.Contains(raw, "Subject: Q3 budget numbers attached") {
		t.Errorf("sent message lacks the model's subject:\n%s", raw)
	}
}

// A reply that lands after the send began changes nothing: the message went
// out with the subject that was confirmed.
func TestTUI_Compose_ModelReplyAfterTheSendBeganIsDropped(t *testing.T) {
	server, _ := subjectLLM(t, "Late subject", 0)
	m, mockClient := composeWithoutSubject(t, server.URL)
	m.compose.MessageID = "<late@example.com>"

	m2, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	reply := subjectReply(t, cmd)
	m3, sendCmd := sendComposeKey(m2, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m4, _ := m3.Update(reply)
	runCmd(sendCmd)
	if len(mockClient.SentRawEmails) != 1 || !strings.Contains(string(mockClient.SentRawEmails[0]), "Subject: q3_budget.xlsx") {
		t.Fatalf("want one message sent with the confirmed guess, got %d", len(mockClient.SentRawEmails))
	}
	if c := m4.(*tuiModel).compose; c != nil && c.Subject == "Late subject" {
		t.Error("a reply after the send began replaced the subject")
	}
}

// A subject the user typed while the model worked is kept.
func TestTUI_Compose_ModelReplyAfterATypedSubjectIsDropped(t *testing.T) {
	server, _ := subjectLLM(t, "Model subject", 0)
	m, _ := composeWithoutSubject(t, server.URL)
	cmd := m.autoSubject()
	if m.compose.Subject != "q3_budget.xlsx" || !m.compose.suggestingSubject {
		t.Fatalf("subject=%q suggesting=%v; want the guess and a request out", m.compose.Subject, m.compose.suggestingSubject)
	}
	reply := subjectReply(t, cmd)

	// Keys reach the review screen while the model works.
	m2, _ := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if m2.compose.FieldEditing != fieldSubject {
		t.Fatal("s did not open the subject while the model was working")
	}
	m2.compose.FieldInput = "Mine"
	m3, _ := sendComposeKey(m2, tea.KeyMsg{Type: tea.KeyEnter})
	m4, _ := m3.Update(reply)
	if got := m4.(*tuiModel).compose; got.Subject != "Mine" || got.suggestingSubject {
		t.Errorf("subject=%q suggesting=%v; want the typed subject kept and the request settled", got.Subject, got.suggestingSubject)
	}
}

// A model that fails leaves the guess in place and says why.
func TestTUI_Compose_ModelFailureKeepsTheGuess(t *testing.T) {
	server, _ := subjectLLM(t, "", http.StatusInternalServerError)
	m, _ := composeWithoutSubject(t, server.URL)

	m2, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m3, _ := m2.Update(subjectReply(t, cmd))
	m2 = m3.(*tuiModel)
	if m2.compose.Subject != "q3_budget.xlsx" || !m2.compose.SendConfirm || m2.compose.suggestingSubject {
		t.Fatalf("subject=%q confirm=%v suggesting=%v; want the guess kept, awaiting confirmation",
			m2.compose.Subject, m2.compose.SendConfirm, m2.compose.suggestingSubject)
	}
	if !strings.Contains(m2.saveStatus, "model not loaded") || !strings.Contains(m2.saveStatus, "keeping the guessed subject") {
		t.Errorf("status %q: want the failure named and the guess kept", m2.saveStatus)
	}
}

// With nothing to guess from, a send warns at once: the model is not asked
// for it and nothing is left marked as pending.
func TestTUI_Compose_NothingToGuessWarnsWithoutAskingTheModel(t *testing.T) {
	server, userMsg := subjectLLM(t, "Should not be asked", 0)
	m, _ := composeWithoutSubject(t, server.URL)
	m.compose.Body = "..\n"
	m.compose.Attachments = nil

	m2, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	runCmd(cmd)
	if !m2.compose.WarnEmptySend || !strings.Contains(m2.compose.WarnEmptyReason, "Subject is empty") {
		t.Fatalf("warn=%v reason=%q; want the empty-subject warning", m2.compose.WarnEmptySend, m2.compose.WarnEmptyReason)
	}
	if m2.compose.suggestingSubject || *userMsg != "" {
		t.Errorf("suggesting=%v asked=%v; a send that warns leaves no request behind", m2.compose.suggestingSubject, *userMsg != "")
	}
}

func TestTUI_Compose_SubjectReplyForAnotherSessionIsIgnored(t *testing.T) {
	server, _ := subjectLLM(t, "Other draft", 0)
	m, _ := composeWithoutSubject(t, server.URL)

	m2, _ := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m3, _ := m2.Update(subjectSuggestedMsg{session: "<someone-else@example.com>", subject: "Other draft"})
	got := m3.(*tuiModel).compose
	if got.Subject != "q3_budget.xlsx" || !got.suggestingSubject {
		t.Errorf("another session's reply was applied: subject=%q suggesting=%v", got.Subject, got.suggestingSubject)
	}
}

func TestTUI_Compose_AutoSubjectOffKeepsTheWarning(t *testing.T) {
	server, userMsg := subjectLLM(t, "Should not be asked", 0)
	m, _ := composeWithoutSubject(t, server.URL)
	off := false
	m.cfg.LLM.AutoSubject = &off

	m2, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd != nil || !m2.compose.WarnEmptySend || m2.compose.Subject != "" {
		t.Fatalf("cmd=%v warn=%v subject=%q; with auto_subject off the warning is what an empty subject gets",
			cmd != nil, m2.compose.WarnEmptySend, m2.compose.Subject)
	}
	if *userMsg != "" {
		t.Error("the model was called with auto_subject off")
	}
}

func TestTUI_Compose_NothingToWriteSubjectFromWarnsInstead(t *testing.T) {
	server, userMsg := subjectLLM(t, "Should not be asked", 0)
	m, _ := composeWithoutSubject(t, server.URL)
	m.compose.Body = ""
	m.compose.Attachments = nil

	m2, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd != nil || !strings.Contains(m2.compose.WarnEmptyReason, "Both Subject and Message Body") {
		t.Fatalf("cmd=%v reason=%q; an empty draft has nothing to write a subject from", cmd != nil, m2.compose.WarnEmptyReason)
	}
	if *userMsg != "" {
		t.Error("the model was called for an empty draft")
	}

	// Attachments alone are something to write about.
	m.compose.WarnEmptySend = false
	m.compose.Attachments = []email.Attachment{{Filename: "agenda.pdf", Data: []byte("x")}}
	m3, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if m3.compose.Subject != "agenda.pdf" || !m3.compose.suggestingSubject {
		t.Fatalf("subject=%q suggesting=%v; an attachment-only draft is named by its file and the model asked", m3.compose.Subject, m3.compose.suggestingSubject)
	}
	subjectReply(t, cmd)
}

// F4 guesses at once, replacing a typed subject because F4 asked, and the
// model's line replaces the guess; a second F4 while it works asks no more.
func TestTUI_Compose_F4GuessesAndAsksTheModel(t *testing.T) {
	server, _ := subjectLLM(t, `"Review meeting agenda"`, 0)
	m, _ := composeWithoutSubject(t, server.URL)
	m.compose.Subject = "typed"

	m2, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyF4})
	if m2.compose.Subject != "q3_budget.xlsx" || !m2.compose.suggestingSubject {
		t.Fatalf("subject=%q suggesting=%v; want the guess and a request out", m2.compose.Subject, m2.compose.suggestingSubject)
	}
	if !strings.Contains(m2.saveStatus, "asking the LLM") {
		t.Errorf("status %q", m2.saveStatus)
	}
	reply := subjectReply(t, cmd)

	if _, again := sendComposeKey(m2, tea.KeyMsg{Type: tea.KeyF4}); again != nil {
		for _, msg := range runCmd(again) {
			if _, ok := msg.(subjectSuggestedMsg); ok {
				t.Fatal("a second F4 started a second request")
			}
		}
	}
	m3, _ := m2.Update(reply)
	if got := m3.(*tuiModel).compose.Subject; got != "Review meeting agenda" {
		t.Errorf("subject = %q; want the model's line", got)
	}
}

// F4 replaces a typed subject with the guess; a model that then fails keeps
// the guess.
func TestTUI_Compose_F4FailureKeepsTheGuess(t *testing.T) {
	server, _ := subjectLLM(t, "", http.StatusInternalServerError)
	m, _ := composeWithoutSubject(t, server.URL)
	m.compose.Subject = "My own subject"

	m2, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyF4})
	m3, _ := m2.Update(subjectReply(t, cmd))
	if got := m3.(*tuiModel).compose.Subject; got != "q3_budget.xlsx" {
		t.Errorf("subject = %q after a failed F4; want the guess kept", got)
	}
}

// Returning from the editor fills the subject at once and asks the model in
// the background; nothing is shown as busy.
func TestTUI_Compose_EditorFinishedGuessesAndAsksTheModel(t *testing.T) {
	server, _ := subjectLLM(t, `"Weekly team sync"`, 0)
	m, _ := composeWithoutSubject(t, server.URL)
	path := filepath.Join(t.TempDir(), "body.txt")
	if err := os.WriteFile(path, []byte("Let us do our weekly team sync tomorrow.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m2, cmd := m.handleComposeEditorFinished(composeEditorFinishedMsg{
		path:         path,
		initialState: &composeState{AccountName: "Personal", From: "user@personal.com", To: "team@example.com"},
	})
	got := m2.(*tuiModel)
	if got.compose.Subject != "Let us do our weekly team sync tomorrow" || !got.compose.suggestingSubject || got.showLoad != "" {
		t.Fatalf("subject=%q suggesting=%v load=%q; want the guess now and the model in the background",
			got.compose.Subject, got.compose.suggestingSubject, got.showLoad)
	}
	reply := subjectReply(t, cmd)
	m3, _ := got.Update(reply)
	if s := m3.(*tuiModel).compose.Subject; s != "Weekly team sync" {
		t.Errorf("subject = %q; want the model's line", s)
	}
}

func TestTUI_Compose_SubjectViewsGeneratingHint(t *testing.T) {
	m, _ := composeWithoutSubject(t, "http://localhost:9999")
	m.compose.suggestingSubject = true
	view := m.renderComposeScreen()
	if !strings.Contains(view, "(generating subject with LLM...)") {
		t.Errorf("view missing generating hint: %s", view)
	}

	m.compose.Subject = "q3_budget.xlsx"
	if view = m.renderComposeScreen(); !strings.Contains(view, "(asking the LLM...)") {
		t.Errorf("view does not say the guess may be replaced: %s", view)
	}

	m.compose.Subject = ""
	m.compose.suggestingSubject = false
	view = m.renderComposeScreen()
	if !strings.Contains(view, "press 's' to edit, F4 to suggest one") {
		t.Errorf("view missing F4 hint: %s", view)
	}
	if !strings.Contains(view, "[F4]") || !strings.Contains(view, "Suggest") {
		t.Errorf("footer missing F4 Suggest: %s", view)
	}
}

func TestTUI_Compose_TypedSubjectIsNoLongerGenerated(t *testing.T) {
	m, _ := composeWithoutSubject(t, "http://unused")
	m.compose.SubjectGenerated = true
	m.compose.FieldEditing = fieldSubject
	m.compose.FieldInput = "Retyped"
	m.commitComposeField()
	if m.compose.SubjectGenerated {
		t.Error("SubjectGenerated stays set after the user retyped the subject")
	}
}

// While a message is being sent the screen shows a dialog with the seconds
// elapsed; Esc cannot cancel the send and says so, and the tick keeps running.
func TestTUI_Compose_SendingDialogCountsAndEscSaysNoCancel(t *testing.T) {
	m, mockClient := composeWithoutSubject(t, "http://unused")
	m.compose.Subject = "Hello"
	m.compose.MessageID = "<s@x>"

	m2, cmd := m.executeSendComposeEmail()
	m = m2.(*tuiModel)
	if cmd == nil || !m.compose.sending {
		t.Fatal("want a send in flight")
	}
	m.compose.sendStart = time.Now().Add(-7 * time.Second)
	view := m.renderLoadingOverlay()
	if !strings.Contains(view, "Sending message... 7s") {
		t.Errorf("dialog lacks the elapsed time:\n%s", view)
	}
	if strings.Contains(view, "cannot be canceled") {
		t.Error("the cancel note should appear only after Esc")
	}

	m3, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = m3.(*tuiModel)
	if !m.compose.sending || !strings.Contains(m.renderLoadingOverlay(), "A send cannot be canceled") {
		t.Errorf("Esc must leave the send running and say it cannot be canceled:\n%s", m.renderLoadingOverlay())
	}

	_, tick := m.Update(sendTickMsg{session: m.compose.MessageID})
	if tick == nil {
		t.Error("the tick stopped while the send was in flight")
	}
	m.compose.sending = false
	if _, tick = m.Update(sendTickMsg{session: m.compose.MessageID}); tick != nil {
		t.Error("the tick kept running after the send ended")
	}
	_ = mockClient
}

// Without a model an empty subject is guessed from the draft at send, and
// the send waits for the confirmation that shows it, marked as guessed.
func TestTUI_Compose_EmptySubjectIsGuessedWithoutAModelThenConfirmed(t *testing.T) {
	m, mockClient := composeWithoutSubject(t, "")

	m2, _ := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if m2.compose.suggestingSubject {
		t.Fatal("asked a model that is not configured")
	}
	if m2.compose.Subject != "q3_budget.xlsx" || !m2.compose.SendConfirm {
		t.Fatalf("subject=%q confirm=%v; want the file's name and the confirmation", m2.compose.Subject, m2.compose.SendConfirm)
	}
	if len(mockClient.SentRawEmails) != 0 {
		t.Fatal("sent before the guessed subject was confirmed")
	}
	if view := m2.renderComposeScreen(); !strings.Contains(view, "Subject (guessed): q3_budget.xlsx") {
		t.Errorf("confirmation does not say the subject was guessed:\n%s", view)
	}

	// Typing a subject over it drops the mark.
	m2.compose.SendConfirm = false
	m2.compose.FieldEditing = fieldSubject
	m2.compose.FieldInput = "Q3"
	m3, _ := sendComposeKey(m2, tea.KeyMsg{Type: tea.KeyEnter})
	if m3.compose.SubjectGenerated || m3.compose.subjectGuessed {
		t.Errorf("a typed subject is still marked generated=%v guessed=%v", m3.compose.SubjectGenerated, m3.compose.subjectGuessed)
	}
}

func TestTUI_Compose_NoModelAndAutoSubjectOffKeepsTheWarning(t *testing.T) {
	m, _ := composeWithoutSubject(t, "")
	m.cfg.LLM.AutoSubject = new(bool)

	m2, _ := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if m2.compose.Subject != "" || !m2.compose.WarnEmptySend {
		t.Errorf("subject=%q warn=%v; with auto_subject off an empty subject gets the warning", m2.compose.Subject, m2.compose.WarnEmptySend)
	}
}

// F4 without a model guesses, replacing a typed subject because F4 asked.
func TestTUI_Compose_F4GuessesWithoutAModel(t *testing.T) {
	m, _ := composeWithoutSubject(t, "")
	m.compose.Subject = "old"
	m.compose.Body = "Hi Alice,\n\nThe Q3 numbers are attached, with the travel budget split out by month this time.\n"

	m2, _ := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyF4})
	if want := "The Q3 numbers are attached, with the travel budget..."; m2.compose.Subject != want {
		t.Errorf("subject = %q, want %q", m2.compose.Subject, want)
	}
	if m2.saveStatus != "Subject guessed from the message" {
		t.Errorf("status = %q", m2.saveStatus)
	}

	m2.compose.Body = ""
	m2.compose.Attachments = nil
	m2.compose.Subject = ""
	m3, _ := sendComposeKey(m2, tea.KeyMsg{Type: tea.KeyF4})
	if m3.compose.Subject != "" || !strings.Contains(m3.saveStatus, "no body or attachments") {
		t.Errorf("subject=%q status=%q; an empty draft has nothing to guess from", m3.compose.Subject, m3.saveStatus)
	}
}

// Returning from the editor without a model fills the subject at once.
func TestTUI_Compose_EditorFinishedGuessesWithoutAModel(t *testing.T) {
	m, _ := composeWithoutSubject(t, "")
	path := filepath.Join(t.TempDir(), "body.txt")
	if err := os.WriteFile(path, []byte("Can we meet tomorrow afternoon? I am free after two.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m2, _ := m.handleComposeEditorFinished(composeEditorFinishedMsg{
		path:         path,
		initialState: &composeState{AccountName: "Personal", From: "user@personal.com", To: "dana@example.com"},
	})
	got := m2.(*tuiModel).compose
	if got.Subject != "Can we meet tomorrow afternoon?" || !got.subjectGuessed || got.suggestingSubject {
		t.Errorf("subject=%q guessed=%v suggesting=%v; want the first sentence, guessed here", got.Subject, got.subjectGuessed, got.suggestingSubject)
	}
}

// An encrypted draft gets no automatic subject: the subject is a header PGP
// leaves in the clear, and a guess would copy the body into it. F4, asked
// for, still fills one.
func TestTUI_Compose_EncryptedDraftGetsNoAutomaticSubject(t *testing.T) {
	server, userMsg := subjectLLM(t, "Should not be asked", 0)
	for _, endpoint := range []string{"", server.URL} {
		m, _ := composeWithoutSubject(t, endpoint)
		m.compose.Encrypt = true

		m2, _ := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
		if m2.compose.Subject != "" || m2.compose.suggestingSubject || !m2.compose.WarnEmptySend {
			t.Errorf("endpoint %q: subject=%q suggesting=%v warn=%v; want the empty-subject warning",
				endpoint, m2.compose.Subject, m2.compose.suggestingSubject, m2.compose.WarnEmptySend)
		}
		if *userMsg != "" {
			t.Fatalf("endpoint %q: an encrypted draft went to the model", endpoint)
		}
	}

	m, _ := composeWithoutSubject(t, "")
	m.compose.Encrypt = true
	if m2, _ := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyF4}); m2.compose.Subject != "q3_budget.xlsx" {
		t.Errorf("F4 on an encrypted draft: subject %q, want the guess it asked for", m2.compose.Subject)
	}

	// With a model configured F4 still only guesses: asking would send the
	// text that is about to be encrypted.
	m, _ = composeWithoutSubject(t, server.URL)
	m.compose.Encrypt = true
	m2, cmd := sendComposeKey(m, tea.KeyMsg{Type: tea.KeyF4})
	runCmd(cmd)
	if *userMsg != "" || m2.compose.suggestingSubject || m2.compose.Subject != "q3_budget.xlsx" {
		t.Errorf("F4 on an encrypted draft: sent %q, suggesting=%v, subject %q", *userMsg, m2.compose.suggestingSubject, m2.compose.Subject)
	}
}
