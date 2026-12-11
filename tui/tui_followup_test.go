package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/followup"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/unicodetest"
)

func followupRecord(t *testing.T, root string) []followup.Entry {
	t.Helper()
	f, err := followup.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return f.Entries
}

func sentMessage(id email.ID) email.Email {
	return email.Email{
		ID: id, Subject: "Question", MessageID: "<sent@example.com>",
		FromRaw:   "Me <user@personal.com>",
		EmailDate: time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC),
	}
}

// Q on a message the user sent asks when to chase a reply and records
// it where `msg followup` and the watcher read. A time it cannot read
// records nothing; Esc leaves nothing behind.
func TestFollowupKeyRecordsOnSentMail(t *testing.T) {
	m, _, root := setupTestComposeModel(t, false)
	const id = email.ID("fu-1")
	m.emails = []email.Email{sentMessage(id)}
	m.eIdx, m.selectedID, m.mode = 0, id, modeIndex

	press(m, "Q")
	if !m.inFollowupPrompt || m.keyScreen() != scrFollowupPrompt {
		t.Fatalf("Q did not open the follow-up prompt (screen %s)", m.keyScreen())
	}
	press(m, "esc")
	if m.inFollowupPrompt || m.followupTarget != nil {
		t.Fatal("Esc left the follow-up prompt or its target behind")
	}

	press(m, "Q")
	typeLine(m, "next blursday")
	press(m, "enter")
	if !m.showError || len(followupRecord(t, root)) != 0 {
		t.Fatalf("a bad time: error shown %v, record %v", m.showError, followupRecord(t, root))
	}
	m.showError, m.err = false, nil

	press(m, "Q")
	typeLine(m, "monday 9am")
	press(m, "enter")
	if m.showError || m.inFollowupPrompt {
		t.Fatalf("enter: error %v, prompt %v", m.err, m.inFollowupPrompt)
	}
	got := followupRecord(t, root)
	if len(got) != 1 || got[0].ID != id || got[0].Account != "Personal" ||
		got[0].MessageID != "<sent@example.com>" || got[0].Subject != "Question" ||
		!got[0].Sent.Equal(m.emails[0].EmailDate) || !got[0].Due.After(got[0].Created) {
		t.Errorf("record = %+v", got)
	}
	if len(m.emails) != 1 {
		t.Errorf("the sent row left the list (%d rows); a reminder moves nothing", len(m.emails))
	}
}

// Q on mail from anyone else is not a prompt: a status line says
// reminders only apply to sent mail, and nothing is recorded.
func TestFollowupKeyRefusesReceivedMail(t *testing.T) {
	m, _, root := setupTestComposeModel(t, false)
	em := sentMessage("fu-2")
	em.FromRaw = "Alice <alice@example.com>"
	m.emails = []email.Email{em}
	m.eIdx, m.selectedID, m.mode = 0, "fu-2", modeIndex

	press(m, "Q")
	if m.inFollowupPrompt || m.followupTarget != nil {
		t.Fatal("Q opened the prompt on received mail")
	}
	if !strings.Contains(m.saveStatus, "only apply to sent mail") {
		t.Errorf("status %q; want the sent-mail wording", m.saveStatus)
	}
	if got := followupRecord(t, root); len(got) != 0 {
		t.Errorf("record = %+v; want none", got)
	}
}

// Under --read-only Q refuses before asking, as H does.
func TestFollowupKeyRefusedReadOnly(t *testing.T) {
	m, _, root := setupTestComposeModel(t, true)
	m.emails = []email.Email{sentMessage("fu-ro")}
	m.eIdx, m.selectedID, m.mode = 0, "fu-ro", modeDetail

	if cmd := press(m, "Q"); !onlyNoticeExpiry(cmd) || m.inFollowupPrompt {
		t.Fatal("Q opened the prompt under --read-only")
	}
	if len(followupRecord(t, root)) != 0 {
		t.Errorf("read-only Q recorded %v", followupRecord(t, root))
	}
	assertReadOnlyNotice(t, m, "Simulated: would set a follow-up reminder for 1 message — nothing changed")
}

// Under --dry-run Q says what it would do instead of asking.
func TestFollowupKeyDryRunReports(t *testing.T) {
	m, _, root := setupTestComposeModel(t, false)
	m.cfg.DryRun, m.cfg.ReadOnly = true, true
	m.emails = []email.Email{sentMessage("fu-dry")}
	m.eIdx, m.selectedID, m.mode = 0, "fu-dry", modeIndex

	press(m, "Q")
	if m.inFollowupPrompt {
		t.Fatalf("prompt opened under --dry-run")
	}
	assertReadOnlyNotice(t, m, "Simulated: would set a follow-up reminder for 1 message — nothing changed")
	if got := followupRecord(t, root); len(got) != 0 {
		t.Errorf("dry-run recorded %+v", got)
	}
}

// The prompt fits its pane: the top-bar prompt box is truncated to
// the room the bar leaves (the mechanism every top-bar prompt uses),
// so at 120 columns no line of the drawn screen is wider than the
// screen and the prompt's own words are on it, whatever the subject.
func TestFollowupPromptFitsThePane(t *testing.T) {
	m, _, _ := setupTestComposeModel(t, false)
	m.width, m.height = 120, 24
	em := sentMessage("fu-wide")
	em.Subject = unicodetest.People[0].Name + " — a long subject that keeps going and going"
	m.emails = []email.Email{em}
	m.eIdx, m.selectedID, m.mode = 0, "fu-wide", modeIndex

	press(m, "Q")
	if !m.inFollowupPrompt {
		t.Fatal("Q did not open the prompt")
	}
	view := email.StripEscapeSequences(m.View())
	for _, line := range strings.Split(view, "\n") {
		if cells := terminal.Cells(line); cells > 120 {
			t.Errorf("line is %d cells at width 120: %q", cells, line)
		}
	}
	if !strings.Contains(view, "Remind me if no reply by?") {
		t.Errorf("prompt line missing from the view:\n%s", view)
	}
	// And the box text itself, cut to a narrow room, loses no character
	// inside a wide or combining one: it ends in the ellipsis instead.
	box, _, ok := m.topBarPromptBox()
	if !ok {
		t.Fatal("no prompt box")
	}
	if cut := truncateBoxText(box, 20); terminal.Cells(cut) > 20 {
		t.Errorf("truncated prompt box %q is %d cells; want at most 20", cut, terminal.Cells(cut))
	}
}
