package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
)

const replyQuote = "On Thu, 1 Jan 2026 10:00:00 +0000, Alice <alice@example.com> wrote:\n> Lunch on Monday?\n"

// replyDraftFixture is a compose session replying to b of the cached
// thread a -> b, signed by an account signature of "Bob", its body
// holding text the owner typed above the template's signature and
// quoted original, with the LLM endpoint answering content.
func replyDraftFixture(t *testing.T, content string, mutate func(*cfg_g.Config)) (*tuiModel, *mailclient.MockMailClient, cachedir.Account, *countingLLM) {
	t.Helper()
	srv := newCountingLLM(t, content)
	m, mock, root := setupTestComposeModel(t, false)
	acc := cachedir.At(root)
	configDir := t.TempDir()
	m.cfg.ConfigDir = configDir
	t.Setenv("HOME", t.TempDir())
	if err := cfg_g.WriteSignature(configDir, "Personal", "Bob\n"); err != nil {
		t.Fatal(err)
	}
	raws := map[email.ID][]byte{
		"a": threadRaw("a", "a", "", "own-text-a", llmThreadBase),
		"b": threadRaw("b", "b", "a", "own-text-b", llmThreadBase.Add(time.Hour)),
	}
	storeThreadRaws(t, acc, llmThreadBase, raws)
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	mock.RawMessages = raws
	for _, id := range []email.ID{"a", "b"} {
		em, err := msg.CachedEmail(acc, id)
		if err != nil || em == nil {
			t.Fatalf("cache hold no summary for %s: %v", id, err)
		}
		m.emails = append(m.emails, *em)
	}
	m.rawEmails = m.emails
	m.cfg.LLM = cfg_g.LLMConfig{Endpoint: srv.server.URL, APIKey: "sk-test"}
	if mutate != nil {
		mutate(m.cfg)
	}
	m.mode = modeCompose
	m.compose = &composeState{
		AccountIndex: 0,
		AccountName:  "Personal",
		From:         "Personal User <user@personal.com>",
		To:           "Alice <alice@example.com>",
		Subject:      "Re: hi",
		Body:         email.SignBody("Some text I typed.\n", "Bob\n", replyQuote),
		OriginalID:   "b",
		InReplyTo:    "<b@x>",
		References:   "<a@x> <b@x>",
		MessageID:    "<draft@x>",
		Vp:           viewport.New(80, 10),
	}
	m.compose.Vp.SetContent(m.compose.Body)
	return m, mock, acc, srv
}

// Ctrl+R asks for an instruction, sends the thread plus it, and puts
// the answer above the quote, signed once -- and a second run signs
// no second time. Nothing is sent.
func TestReplyDraftInsertsAboveQuoteSignedOnce(t *testing.T) {
	m, mock, _, srv := replyDraftFixture(t, "Thanks for writing. \x1b[31mred\x1b[0m Monday does not work; Tuesday does.", nil)
	_ = mock

	press(m, "ctrl+r")
	if !m.inReplyDraftPrompt || m.keyScreen() != scrDraftPrompt {
		t.Fatalf("Ctrl+R did not open the instruction prompt (screen %s)", m.keyScreen())
	}
	if problems := m.stateProblems(); len(problems) != 0 {
		t.Fatalf("state problems with the prompt open: %v", problems)
	}
	if !strings.Contains(m.View(), "Draft a reply. Instruction") {
		t.Error("the prompt text is missing from the compose screen")
	}
	press(m, "esc")
	if m.inReplyDraftPrompt {
		t.Fatal("Esc left the prompt open")
	}

	press(m, "ctrl+r")
	typeLine(m, "decline politely, propose Tuesday")
	cmd := press(m, "enter")
	if cmd == nil {
		t.Fatal("Enter started no draft request")
	}
	if !m.compose.draftingReply || m.inReplyDraftPrompt {
		t.Fatalf("drafting %v, prompt %v; want the request in flight, prompt closed", m.compose.draftingReply, m.inReplyDraftPrompt)
	}
	if problems := m.stateProblems(); len(problems) != 0 {
		t.Fatalf("state problems while drafting: %v", problems)
	}
	drain(t, m, cmd)
	if m.compose.draftingReply {
		t.Fatal("the draft request never finished")
	}
	body := m.compose.Body
	if !strings.Contains(body, "Tuesday does") {
		t.Fatalf("body lacks the drafted reply:\n%s", body)
	}
	if strings.Contains(body, "\x1b") {
		t.Errorf("the model's escape sequences reached the body:\n%q", body)
	}
	draftAt := strings.Index(body, "Thanks for writing.")
	typedAt := strings.Index(body, "Some text I typed.")
	sigAt := strings.Index(body, "\n-- \n")
	quoteAt := strings.Index(body, "On Thu,")
	if !(draftAt >= 0 && draftAt < typedAt && typedAt < sigAt && sigAt < quoteAt) {
		t.Errorf("want draft < typed text < signature < quote:\n%s", body)
	}
	if n := strings.Count(body, "\n-- \n"); n != 1 {
		t.Errorf("the body has %d signature delimiters, want exactly one:\n%s", n, body)
	}
	user := srv.userText()
	if !strings.Contains(user, "decline politely, propose Tuesday") || !strings.Contains(user, "own-text-b") {
		t.Errorf("request lacks the instruction or the thread:\n%s", truncateForTest(user, 300))
	}
	if strings.Contains(user, "quoted-original") {
		t.Errorf("request re-reads a quoted original:\n%s", truncateForTest(user, 300))
	}

	// A second run inserts its draft above the first, still signed once.
	press(m, "ctrl+r")
	typeLine(m, "shorter")
	drain(t, m, press(m, "enter"))
	body = m.compose.Body
	if n := strings.Count(body, "\n-- \n"); n != 1 {
		t.Errorf("after re-running, %d signature delimiters:\n%s", n, body)
	}
	if again := strings.Index(body, "Thanks for writing."); again < 0 || again > sigAt {
		t.Errorf("the first draft is no longer above the signature:\n%s", body)
	}
	if srv.hits.Load() != 2 {
		t.Errorf("endpoint hits = %d, want 2", srv.hits.Load())
	}
}

// Esc while the model writes cancels the request's context; the
// reply it still sends inserts nothing.
func TestReplyDraftEscCancelsTheRequest(t *testing.T) {
	m, _, _, _ := replyDraftFixture(t, "Too late.", nil)
	bodyBefore := m.compose.Body
	press(m, "ctrl+r")
	typeLine(m, "be brief")
	cmd := press(m, "enter")
	if cmd == nil || !m.compose.draftingReply {
		t.Fatalf("cmd %v, drafting %v; want a request in flight", cmd != nil, m.compose.draftingReply)
	}
	press(m, "esc")
	if m.compose.draftingReply || m.replyDraftCancel != nil {
		t.Fatal("Esc left the draft in flight")
	}
	if !strings.Contains(m.saveStatus, "cancel") {
		t.Errorf("status = %q, want the cancellation said", m.saveStatus)
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		m.Update(msg)
	case <-time.After(10 * time.Second):
		t.Fatal("the cancelled request never returned")
	}
	if m.compose.Body != bodyBefore {
		t.Errorf("the cancelled request changed the body:\n%s", m.compose.Body)
	}
	if problems := m.stateProblems(); len(problems) != 0 {
		t.Errorf("state problems after the late reply: %v", problems)
	}
}

// The refusals come before anything is asked: --read-only (the
// thread would go to the endpoint), --dry-run, no LLM configured,
// and a compose session that is not a reply.
func TestReplyDraftRefusals(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*cfg_g.Config)
		body   func(m *tuiModel)
		want   string
	}{
		{"read-only", func(c *cfg_g.Config) { c.ReadOnly = true }, nil, "read-only"},
		{"dry-run", func(c *cfg_g.Config) { c.DryRun = true }, nil, "dry-run"},
		{"unconfigured", func(c *cfg_g.Config) { c.LLM.Endpoint = "" }, nil, "not configured"},
		{"not a reply", nil, func(m *tuiModel) {
			m.compose.OriginalID, m.compose.InReplyTo, m.compose.References = "", "", ""
		}, "only for a reply"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _, srv := replyDraftFixture(t, "unused", tc.mutate)
			if tc.body != nil {
				tc.body(m)
			}
			if cmd := press(m, "ctrl+r"); cmd != nil {
				t.Fatal("Ctrl+R started a request past its refusal")
			}
			if m.inReplyDraftPrompt {
				t.Fatal("the prompt opened past its refusal")
			}
			if !m.showError || m.err == nil || !strings.Contains(m.err.Error(), tc.want) {
				t.Errorf("error = %v (shown %v), want %q said", m.err, m.showError, tc.want)
			}
			if srv.hits.Load() != 0 {
				t.Errorf("endpoint asked %d times past the refusal", srv.hits.Load())
			}
		})
	}
}

// insertLLMReplyDraft over the bodies a reply actually has: signed
// template, unsigned template, plain text, and a body already
// drafted (a resumed draft, a re-run).
func TestInsertLLMReplyDraftSignsOnce(t *testing.T) {
	cases := []struct {
		name string
		body string
		sig  string
	}{
		{"signed template", email.SignBody("", "Bob\n", replyQuote), "Bob\n"},
		{"unsigned template", email.SignBody("", "", replyQuote), "Bob\n"},
		{"typed and signed", email.SignBody("mine\n", "Bob\n", replyQuote), "Bob\n"},
		{"plain text", "mine\n", "Bob\n"},
		{"no signature anywhere", email.SignBody("mine\n", "", replyQuote), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			once := insertLLMReplyDraft(tc.body, "Drafted reply.", tc.sig)
			assertDraftPlaced(t, once, "Drafted reply.")
			// Resuming or re-running over the result signs no second time.
			twice := insertLLMReplyDraft(once, "Second draft.", tc.sig)
			assertDraftPlaced(t, twice, "Second draft.")
		})
	}
}

func assertDraftPlaced(t *testing.T, body, draft string) {
	t.Helper()
	delims := 0
	for _, line := range strings.Split(body, "\n") {
		if line == "-- " || line == "--" {
			delims++
		}
	}
	wantDelims := 1
	if !strings.Contains(body, "Bob") {
		wantDelims = 0
	}
	if delims != wantDelims {
		t.Errorf("%d signature delimiters, want %d:\n%s", delims, wantDelims, body)
	}
	q := strings.Index(body, "On Thu,")
	d := strings.Index(body, draft)
	if d < 0 {
		t.Fatalf("draft missing:\n%s", body)
	}
	if q >= 0 && d > q {
		t.Errorf("draft is below the quote:\n%s", body)
	}
}

// The prompt and the busy line fit the pane at 60, 80 and 120 columns.
func TestReplyDraftPromptFitsWidths(t *testing.T) {
	m, _, _, _ := replyDraftFixture(t, "Drafted.", nil)
	for _, w := range []int{60, 80, 120} {
		m.width, m.height = w, 24
		press(m, "ctrl+r")
		if !m.inReplyDraftPrompt {
			t.Fatal("the prompt did not open")
		}
		for _, line := range strings.Split(email.StripEscapeSequences(m.View()), "\n") {
			if cells := terminal.Cells(line); cells > w {
				t.Errorf("width %d, prompt open: line is %d cells: %q", w, cells, line)
			}
		}
		press(m, "esc")
	}
}
