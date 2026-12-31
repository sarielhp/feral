package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// A saved set or a Screener listing asked for in one account and answered
// after a switch used to be shown in the other, whose keys then acted on it.
func TestLateListingsOfAnotherAccountAreDropped(t *testing.T) {
	b := undoFixture(t, "jmap")
	m := b.m
	before := m.currentF
	_, _ = m.Update(virtualMailboxLoadedMsg{account: "Other", name: "bills", emails: []*email.Email{{ID: "x"}}})
	if m.currentF != before || len(m.emails) != 3 {
		t.Errorf("another account's saved set opened: folder %q, %d rows", m.currentF, len(m.emails))
	}

	m.screener = &screenerState{open: true, folder: "Screener", account: "Home"}
	late := screenerLoadedMsg{account: "Other", folder: "Screener", emails: []email.Email{{ID: "x", FromRaw: "new@example.com"}}}
	_, _ = m.Update(late)
	if len(m.screener.groups) != 0 {
		t.Error("another account's Screener listing was shown")
	}
	late.account = "Home"
	_, _ = m.Update(late)
	if len(m.screener.groups) != 1 {
		t.Error("the account's own Screener listing was dropped")
	}
}

// The commands that run in the background use the account they were asked in.
func TestBackgroundCommandsKeepTheirAccount(t *testing.T) {
	b := undoFixture(t, "jmap")
	summarize, classify := b.m.summarizeEmailCmd("m1"), b.m.bgClassifyCmd([]email.ID{"m1"})
	other := &mailclient.MockMailClient{Err: errors.New("asked the wrong account"), Cfg: &cfg_g.Config{}}
	b.m.client = other
	if got, ok := classify().(classifyDoneMsg); !ok {
		t.Errorf("classify answered %#v", got)
	}
	if got, ok := summarize().(summaryLoadedMsg); !ok || got.id != "m1" || (got.err != nil && strings.Contains(got.err.Error(), "wrong account")) {
		t.Errorf("summarize answered %#v", got)
	}
}
