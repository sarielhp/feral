package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// A message with a List-Id defaults the K form to the list kind, pre-filled
// with that List-Id; cycling reaches sender and subject and back, and saving
// stores a list rule. Applying now files only the listed message.
func TestRuleFromMessageListDefaultSavesAndApplies(t *testing.T) {
	f := ruleFormModel(t)
	m := f.m
	m.emails[m.eIdx].ListID = "dev.lists.example.org"

	openRuleForm(t, f)
	form := m.ruleForm
	if form.kind != ruleMatchList || form.text != "dev.lists.example.org" {
		t.Fatalf("prefill = kind %v text %q, want list dev.lists.example.org", form.kind, form.text)
	}
	if label := form.matchLabel(); label != "list" {
		t.Fatalf("match label = %q, want list", label)
	}
	// The cycle offers every kind the message has, and returns to list.
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyUp})
	if form.kind != ruleMatchSender || form.text != "alice@lists.example" {
		t.Fatalf("cycle to sender = kind %v text %q", form.kind, form.text)
	}
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyUp})
	if form.kind != ruleMatchSubject || form.text != "Invoice 42 from Alice" {
		t.Fatalf("cycle to subject = kind %v text %q", form.kind, form.text)
	}
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyUp})
	if form.kind != ruleMatchList || form.text != "dev.lists.example.org" {
		t.Fatalf("cycle back to list = kind %v text %q", form.kind, form.text)
	}

	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	pressKeys(t, m, "Projects")
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !form.applyPrompt {
		t.Fatalf("Enter did not save (err %q)", form.err)
	}
	rules := f.rules(t)
	if len(rules) != 1 || rules[0].List != "dev.lists.example.org" || rules[0].Sender != "" ||
		rules[0].Subject != "" || rules[0].Label != "Projects" {
		t.Fatalf("saved rules = %+v, want a list rule -> Projects", rules)
	}
	if !strings.Contains(m.saveStatus, "list dev.lists.example.org -> Projects") {
		t.Fatalf("status = %q, want the list rule named", m.saveStatus)
	}
	cmd := pressRule(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	settleRule(t, m, cmd)
	if len(f.mock.MovedEmails) != 1 || len(f.mock.MovedEmails[0].MessageIDs) != 1 ||
		f.mock.MovedEmails[0].MessageIDs[0] != "r1" || f.mock.MovedEmails[0].DestLabel != "Projects" {
		t.Fatalf("moves = %+v, want only the listed r1 filed into Projects", f.mock.MovedEmails)
	}
}
