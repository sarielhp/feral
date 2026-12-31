package tui

import (
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
)

// Mail one of the user's accounts sent to another is received mail there. It
// counted as the user's own, so a reply in the receiving account was
// addressed to that account itself.
func TestMailFromMyOtherAccountIsReceivedMail(t *testing.T) {
	b := undoFixture(t, "jmap")
	m := b.m
	m.cfg.Accounts = []cfg_acc.AccountConfig{
		{Name: "Home", Type: "jmap", UserEmail: "me@home.example"},
		{Name: "Work", Type: "outlook", UserEmail: "me@work.example"},
	}
	m.cfg.MyEmails = []string{"me@home.example", "old@me.example"}
	for name, tc := range map[string]struct {
		from, to, cc, account string
		own                   bool
	}{
		"from my other account":             {from: "Me <me@work.example>", to: "Me <me@home.example>"},
		"from an old address":               {from: "old@me.example", to: "me@home.example"},
		"from my other account, in Bcc":     {from: "me@work.example"},
		"in the unified inbox":              {from: "me@home.example", to: "me@work.example", account: "Work"},
		"a note to myself":                  {from: "me@home.example", to: "me@home.example", own: true},
		"my mail to a colleague":            {from: "me@home.example", to: "ann@x.example", own: true},
		"from my other account, to someone": {from: "me@work.example", to: "ann@x.example", cc: "me@home.example", own: true},
	} {
		m.rawEmails = []email.Email{{ID: "x", FromRaw: tc.from, ToRaw: tc.to, CcRaw: tc.cc, Account: tc.account}}
		m.markOwnMail()
		if got := m.rawEmails[0].IsAuthored; got != tc.own {
			t.Errorf("%s: counted as my own = %v, want %v", name, got, tc.own)
		}
	}
}
