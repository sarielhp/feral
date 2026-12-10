package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/pgp"
)

// sendLaterModel is a compose session on the Personal account of
// setupTestComposeModel, with a local draft on disk, as a session opened in
// the editor leaves it.
func sendLaterModel(t *testing.T, readOnly bool) (*tuiModel, *mailclient.MockMailClient, string) {
	t.Helper()
	m, mock, root := setupTestComposeModel(t, readOnly)
	m.mode = modeCompose
	m.compose = &composeState{
		AccountIndex: 0,
		AccountName:  "Personal",
		From:         "Personal User <user@personal.com>",
		To:           "dest@example.com",
		Subject:      "Later please",
		Body:         "Hello later.\n-- \nBob\n",
	}
	m.compose.Vp.SetContent(m.compose.Body)
	path, err := m.saveLocalDraft()
	if err != nil {
		t.Fatal(err)
	}
	m.compose.DraftPath = path
	return m, mock, root
}

// fixSendLaterClock pins the instant the prompt reads a time against.
func fixSendLaterClock(t *testing.T, now time.Time) {
	t.Helper()
	previous := sendLaterNow
	sendLaterNow = func() time.Time { return now }
	t.Cleanup(func() { sendLaterNow = previous })
}

func pressCtrlY(m *tuiModel) {
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlY})
}

// Ctrl+Y opens the prompt over compose; an unreadable time and a past one
// are shown in the prompt, which stays open with its text; Esc returns to
// the unchanged compose session.
func TestSendLaterPromptInvalidPastAndEsc(t *testing.T) {
	m, _, root := sendLaterModel(t, false)
	fixSendLaterClock(t, time.Date(2026, 12, 20, 8, 0, 0, 0, time.Local))
	body, to, subject := m.compose.Body, m.compose.To, m.compose.Subject

	pressCtrlY(m)
	if !m.inSendLaterPrompt || m.keyScreen() != scrSendLaterPrompt || m.drawnScreen() != scrSendLaterPrompt {
		t.Fatalf("Ctrl+Y did not open the send-later prompt (screen %s/%s)", m.keyScreen(), m.drawnScreen())
	}
	if problems := m.stateProblems(); len(problems) != 0 {
		t.Fatalf("state problems with the prompt open: %v", problems)
	}
	if view := m.View(); !strings.Contains(view, "Send when? (e.g. +2h, tomorrow 8am, 2026-12-20 08:00)") {
		t.Fatalf("prompt text missing from the screen:\n%s", view)
	}

	typeLine(m, "next blursday")
	press(m, "enter")
	if !m.inSendLaterPrompt || m.sendLaterQuery != "next blursday" {
		t.Fatalf("an unreadable time closed the prompt or ate its text (%v, %q)", m.inSendLaterPrompt, m.sendLaterQuery)
	}
	if !strings.Contains(m.sendLaterErr, "unrecognized time") || !strings.Contains(m.View(), "unrecognized time") {
		t.Fatalf("the error is not in the prompt: err %q", m.sendLaterErr)
	}
	if entries, _ := outbox.List(outbox.Dir(root)); len(entries) != 0 {
		t.Fatalf("an unreadable time queued %d entries", len(entries))
	}

	// A past time is the other refusal, also in the prompt.
	for range "next blursday" {
		press(m, "backspace")
	}
	typeLine(m, "2026-12-20 07:00")
	press(m, "enter")
	if !m.inSendLaterPrompt || !strings.Contains(m.sendLaterErr, "not in the future") {
		t.Fatalf("a past time: prompt %v, err %q", m.inSendLaterPrompt, m.sendLaterErr)
	}

	press(m, "esc")
	if m.inSendLaterPrompt || m.sendLaterQuery != "" || m.sendLaterErr != "" {
		t.Fatal("Esc left the prompt, its text or its error behind")
	}
	if m.compose == nil || m.mode != modeCompose || m.compose.Body != body || m.compose.To != to || m.compose.Subject != subject {
		t.Fatalf("Esc changed the compose session: %+v", m.compose)
	}
	if problems := m.stateProblems(); len(problems) != 0 {
		t.Fatalf("state problems after Esc: %v", problems)
	}
}

// A valid time builds the message as an immediate send would -- signature
// in its body, dated when it is due -- and queues it in format 2 under
// outbox/scheduled/, then closes the session like a send and retires the
// local draft.
func TestSendLaterQueuesScheduledEntry(t *testing.T) {
	m, mock, root := sendLaterModel(t, false)
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.Local)
	fixSendLaterClock(t, now)
	due := now.Add(2 * time.Hour)
	draftPath := m.compose.DraftPath

	pressCtrlY(m)
	typeLine(m, "+2h")
	press(m, "enter")

	if m.compose != nil || m.mode == modeCompose || m.inSendLaterPrompt {
		t.Fatalf("scheduling did not close the session (compose %v, mode %v, prompt %v)", m.compose != nil, m.mode, m.inSendLaterPrompt)
	}
	if !strings.HasPrefix(m.saveStatus, "Scheduled for ") || !strings.Contains(m.saveStatus, due.Format("2006-01-02 15:04")) {
		t.Fatalf("status %q; want it to say when it is scheduled for", m.saveStatus)
	}
	if _, err := os.Stat(draftPath); !os.IsNotExist(err) {
		t.Errorf("the local draft was not retired (stat err %v)", err)
	}

	entries, err := outbox.List(outbox.Dir(root))
	if err != nil || len(entries) != 1 {
		t.Fatalf("queued %d entries, err %v; want one scheduled", len(entries), err)
	}
	entry := entries[0]
	if entry.Format != 2 || !entry.SendAfter.Equal(due) || entry.Account != "Personal" ||
		entry.Subject != "Later please" || len(entry.To) != 1 || entry.To[0] != "dest@example.com" {
		t.Errorf("entry = %+v; want format 2 due %v from Personal to dest@example.com", entry, due)
	}

	// On disk it is format 2 in the scheduled subdirectory, where a build
	// from before format 2 never looks.
	scheduled := filepath.Join(outbox.Dir(root), "scheduled")
	files, _ := filepath.Glob(filepath.Join(scheduled, "*.json"))
	if len(files) != 1 {
		t.Fatalf("scheduled dir holds %d entries, want one", len(files))
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var onDisk struct {
		Format    int       `json:"format"`
		SendAfter time.Time `json:"send_after"`
	}
	if err = json.Unmarshal(data, &onDisk); err != nil {
		t.Fatal(err)
	}
	if onDisk.Format != 2 || !onDisk.SendAfter.Equal(due) {
		t.Errorf("on disk: format %d, send_after %v; want 2 and %v", onDisk.Format, onDisk.SendAfter, due)
	}
	if top, _ := filepath.Glob(filepath.Join(outbox.Dir(root), "*.json")); len(top) != 0 {
		t.Errorf("%d entries in the outbox root, where an old build would send one at once", len(top))
	}

	// The payload is the built message: signed body, dated when due.
	_, payload, err := outbox.Get(outbox.Dir(root), entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	text := string(payload)
	for _, want := range []string{
		"To: dest@example.com", "Subject: Later please", "Hello later.", "--=20\r\nBob",
		"Date: " + due.Format(time.RFC1123Z),
	} {
		if !strings.Contains(text, want) {
			t.Errorf("queued payload lacks %q:\n%s", want, text)
		}
	}
	if len(mock.SentRawEmails) != 0 {
		t.Errorf("the message was sent now (%d sends), not queued", len(mock.SentRawEmails))
	}
}

// A standalone compose (a reply from the command line) closes the program
// after scheduling, as it does after a send.
func TestSendLaterStandaloneComposeQuits(t *testing.T) {
	m, _, root := sendLaterModel(t, false)
	m.standaloneCompose = true
	fixSendLaterClock(t, time.Date(2026, 12, 20, 8, 0, 0, 0, time.Local))

	pressCtrlY(m)
	typeLine(m, "+1h")
	cmd := press(m, "enter")
	if !drain(t, m, cmd) {
		t.Fatal("a standalone compose did not quit after scheduling")
	}
	if entries, _ := outbox.List(outbox.Dir(root)); len(entries) != 1 {
		t.Errorf("%d entries queued, want the scheduled one", len(entries))
	}
}

// An encrypting session queues the protected message, not the clear one:
// what sits in the outbox is what will be sent.
func TestSendLaterEncryptingSessionQueuesProtectedMessage(t *testing.T) {
	tuiGpgKeyring(t)
	m, _, root := sendLaterModel(t, false)
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.Local)
	fixSendLaterClock(t, now)
	m.compose.Sign, m.compose.Encrypt = true, true
	m.compose.From = "user@personal.com"
	m.compose.To = "user@personal.com"

	pressCtrlY(m)
	typeLine(m, "+2h")
	press(m, "enter")

	entries, err := outbox.List(outbox.Dir(root))
	if err != nil || len(entries) != 1 {
		t.Fatalf("queued %d entries, err %v", len(entries), err)
	}
	_, payload, err := outbox.Get(outbox.Dir(root), entries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(payload, []byte("Hello later")) {
		t.Fatalf("the queued message is in the clear:\n%s", payload)
	}
	if want := "Date: " + now.Add(2*time.Hour).Format(time.RFC1123Z); !bytes.Contains(payload, []byte(want)) {
		t.Errorf("queued payload lacks %q (dated when due):\n%s", want, payload)
	}
	result := pgp.Process(context.Background(), payload, pgp.Options{Verify: true, Decrypt: true})
	if result.Status == nil || !result.Status.Decrypted || !result.Status.ValidSig {
		t.Fatalf("status = %+v, want a message both signed and encrypted", result.Status)
	}
	if !bytes.Contains(result.Raw, []byte("Hello later")) {
		t.Fatalf("decrypted = %q", result.Raw)
	}
}

// Ctrl+Y is refused before the prompt opens -- under --read-only, under
// --dry-run, and for an account that refuses changes -- with the message
// `send --at` gives, and nothing is queued.
func TestSendLaterRefusals(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(m *tuiModel)
		want    string
	}{
		{
			name:    "read-only session",
			prepare: func(m *tuiModel) { m.cfg.ReadOnly = true },
			want:    "queueing refused under --read-only",
		},
		{
			name:    "dry run",
			prepare: func(m *tuiModel) { m.cfg.DryRun = true },
			want:    "--dry-run",
		},
		{
			name: "account marked read-only",
			prepare: func(m *tuiModel) {
				m.cfg.Accounts[1].ReadOnly = true
				m.compose.AccountIndex, m.compose.AccountName = 1, "Work"
			},
			want: "queueing refused: account Work is read-only",
		},
		{
			name: "account read-only by construction",
			prepare: func(m *tuiModel) {
				m.cfg.Accounts[1].Type = "imap"
				m.compose.AccountIndex, m.compose.AccountName = 1, "Work"
			},
			want: "queueing refused: account Work is read-only",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _, root := sendLaterModel(t, false)
			tc.prepare(m)
			pressCtrlY(m)
			if m.inSendLaterPrompt {
				t.Fatal("the prompt opened where send later is refused")
			}
			if !m.showError || m.err == nil || !strings.Contains(m.err.Error(), tc.want) {
				t.Fatalf("error = %v; want it to contain %q", m.err, tc.want)
			}
			if entries, _ := outbox.List(outbox.Dir(root)); len(entries) != 0 {
				t.Errorf("%d entries queued under a refusal", len(entries))
			}
			if m.compose == nil {
				t.Error("the compose session was closed by a refusal")
			}
		})
	}
}

// The prompt, typed or showing its error, fits the pane at every width the
// screen tests draw.
func TestSendLaterPromptWidths(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		for _, typed := range []string{"+2h", "next blursday"} {
			m, _, _ := sendLaterModel(t, false)
			m.width, m.height = width, 30
			pressCtrlY(m)
			typeLine(m, typed)
			if typed == "next blursday" {
				press(m, "enter")
			}
			for name, view := range map[string]string{"View": m.View(), "compose": m.renderComposeScreen()} {
				for _, line := range strings.Split(view, "\n") {
					if w := ansi.StringWidth(line); w > width {
						t.Errorf("width %d, typed %q: a %s line is %d cells wide: %q", width, typed, name, w, line)
					}
				}
			}
			if problems := m.stateProblems(); len(problems) != 0 {
				t.Errorf("width %d, typed %q: %v", width, typed, problems)
			}
		}
	}
}
