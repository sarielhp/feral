package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
)

// The TUI builds its client without mailops.GetClientForSending, so its
// compose send carries the same refusal: an account whose login is not
// an email address (and which sets no user_email) is refused before
// anything is dispatched, naming the command that sets its address.
func TestComposeSendRefusesAccountWithoutSendAddress(t *testing.T) {
	mock := &mailclient.MockMailClient{Cfg: &cfg_g.Config{
		AccountCache:    cachedir.At(t.TempDir()),
		SelectedAccount: "work",
		Accounts: []cfg_acc.AccountConfig{
			{Name: "work", Username: "work-login", Type: "outlook"},
		},
	}}
	m := newTuiModel(mock, "INBOX", nil)
	m.compose = &composeState{
		AccountName: "work",
		From:        "work-login",
		To:          "you@example.com", Subject: "s", Body: "b",
	}

	_, cmd := m.executeSendComposeEmail()
	if cmd != nil {
		t.Fatal("a send command was dispatched for an account with no send address")
	}
	if !m.showError || m.err == nil || !strings.Contains(m.err.Error(), "feral account user-email work <addr>") {
		t.Fatalf("err = %v (showError %v), want the no-address refusal naming the fix", m.err, m.showError)
	}
	if len(mock.SentRawEmails) != 0 {
		t.Errorf("%d message(s) were sent, want none", len(mock.SentRawEmails))
	}
}
