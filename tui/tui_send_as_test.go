package tui

import (
	"net/mail"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"

	tea "github.com/charmbracelet/bubbletea"
)

func sendAsWorkAccount() cfg_acc.AccountConfig {
	return cfg_acc.AccountConfig{
		Name: "Work", DisplayName: "Work User", Type: "jmap",
		Username: "user@work.example", UserName: "Worker",
		SendAs: []cfg_acc.SendAsAddress{
			{Address: "alias@work.example", Name: "Alias Name", Verified: "2026-01-01T00:00:00Z"},
		},
	}
}

func composeModelWithSendAs(t *testing.T) *tuiModel {
	t.Helper()
	m, _, _ := setupTestComposeModel(t, false)
	m.cfg.Accounts[1] = sendAsWorkAccount()
	m.mode = modeCompose
	m.compose = &composeState{
		AccountIndex: 0,
		AccountName:  "Personal",
		From:         "user@personal.com",
		To:           "dest@example.com",
		Subject:      "s",
		Body:         "Hello",
	}
	return m
}

// In compose, F3 shows each account's verified send-as addresses under
// it, and choosing one selects that account sending as it.
func TestComposePickerShowsSendAsRowsAndChoosesOne(t *testing.T) {
	m := composeModelWithSendAs(t)
	m.openAccountOverlay()
	view := m.View()
	if !strings.Contains(view, "as alias@work.example") {
		t.Fatalf("compose picker lacks the send-as row:\n%s", view)
	}
	// Personal (row 0), Work (row 1), its alias (row 2).
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if m.accountCursor != 2 {
		t.Fatalf("cursor = %d, want the send-as row 2", m.accountCursor)
	}
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*tuiModel)
	if m.accountOverlayOpen {
		t.Fatal("choosing a row did not close the picker")
	}
	if m.compose.AccountIndex != 1 || m.compose.AccountName != "Work" {
		t.Fatalf("chose account %d/%q, want Work", m.compose.AccountIndex, m.compose.AccountName)
	}
	if m.compose.From != "Alias Name <alias@work.example>" {
		t.Fatalf("From = %q, want the send-as address under its name", m.compose.From)
	}
}

// Choosing the account row itself sends as the primary address, even
// after a send-as was chosen for the same account.
func TestComposePickerAccountRowUsesPrimary(t *testing.T) {
	m := composeModelWithSendAs(t)
	m.compose.AccountIndex = 1
	m.compose.AccountName = "Work"
	m.compose.From = "Alias Name <alias@work.example>"
	m.openAccountOverlay()
	// The picker opens on the row the current From names.
	if m.accountCursor != 2 {
		t.Fatalf("cursor = %d, want the current send-as row 2", m.accountCursor)
	}
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*tuiModel)
	if !strings.Contains(m.compose.From, "user@work.example") || strings.Contains(m.compose.From, "alias@work.example") {
		t.Fatalf("From = %q, want the primary address", m.compose.From)
	}
}

// The index view's F3 switches the browsed account and must not show
// send-as rows.
func TestIndexPickerShowsNoSendAsRows(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "personal", DisplayName: "Personal", Type: "gmail", Username: "user@personal.com"},
		sendAsWorkAccount(),
	}
	accs[1].Name = "work"
	m := newTestMultiAccountModel(accs, "personal")
	m.openAccountOverlay()
	view := m.View()
	if strings.Contains(view, "alias@work.example") {
		t.Fatalf("index picker shows send-as rows:\n%s", view)
	}
	if len(m.accountRows()) != 2 {
		t.Fatalf("index picker rows = %d, want one per account", len(m.accountRows()))
	}
}

// A resumed draft's send-as From maps back to its account, and the draft
// keeps that From; a From the account may not send as resets to primary.
func TestAccountForSenderMapsSendAsAndDraftKeepsIt(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "personal", DisplayName: "Personal", Type: "gmail", Username: "user@personal.com"},
		sendAsWorkAccount(),
	}
	m := newTestMultiAccountModel(accs, "personal")
	idx, ok := m.accountForSender("Alias Name <alias@work.example>")
	if !ok || idx != 1 {
		t.Fatalf("accountForSender(alias) = %d, %v; want Work (1)", idx, ok)
	}
	work := accs[1]
	if got := resumedDraftFrom("Alias Name <alias@work.example>", work, m.cfg); got != "Alias Name <alias@work.example>" {
		t.Errorf("resumed draft From = %q, want the chosen send-as kept", got)
	}
	if got := resumedDraftFrom("stranger@example.com", work, m.cfg); strings.Contains(got, "stranger") {
		t.Errorf("resumed draft From = %q, want it reset to the primary", got)
	}
}

// A reply (and forward, through the same helper) goes out as the
// send-as address the original was sent to, and otherwise as the
// preferred account's primary.
func TestReplyFromHeaderChoosesSendAs(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "personal", DisplayName: "Personal", Type: "gmail", Username: "user@personal.com", UserName: "Personal User"},
		sendAsWorkAccount(),
	}
	m := newTestMultiAccountModel(accs, "personal")
	hdr := mail.Header{"To": {"Worker <user@work.example>"}, "Cc": {"alias@work.example"}}
	acc, idx, from := m.fromForHeaders(hdr, 0)
	if acc.Name != "Work" || idx != 1 || from != "Alias Name <alias@work.example>" {
		t.Fatalf("fromForHeaders = %s/%d/%q, want Work/the alias", acc.Name, idx, from)
	}
	none := mail.Header{"To": {"user@work.example"}}
	acc, idx, from = m.fromForHeaders(none, 0)
	if acc.Name != "personal" || idx != 0 || !strings.Contains(from, "user@personal.com") {
		t.Fatalf("no send-as match = %s/%d/%q, want the preferred account's primary", acc.Name, idx, from)
	}
	// Through sendAsReplyFrom, with the original's account as a
	// candidate behind the active one: the headers here use the
	// personal account as preferred but name Work's alias.
	orig := mail.Header{"Delivered-To": {"alias@work.example"}}
	acc, idx, from = m.sendAsReplyFrom(orig, 0, &mailclient.MockMailClient{Cfg: &cfg_g.Config{SelectedAccount: "Work"}})
	if idx != 1 || from != "Alias Name <alias@work.example>" {
		t.Fatalf("sendAsReplyFrom = %s/%q, want Work's alias", acc.Name, from)
	}
}
