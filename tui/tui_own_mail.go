package tui

import (
	"slices"
	"strings"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
)

// markOwnMail marks every message whose sender is one of the user's own
// addresses (my_emails and the accounts' user_email) as authored, wherever it
// is filed: its row then shows the recipient, as a Sent folder's do, and a
// reply to it goes to that recipient rather than back to the user. It only
// ever sets the mark; a row a Sent folder marked keeps it. Mail another of the
// user's accounts sent to this one is received mail here (sentToSelf): a reply
// to it was addressed to the account it was written from.
func (m *tuiModel) markOwnMail() {
	own := m.cfg.OwnAddresses()
	if len(own) == 0 {
		return
	}
	for i := range m.rawEmails {
		e := &m.rawEmails[i]
		if e.IsAuthored || e.FromRaw == "" {
			continue
		}
		if _, addr := email.ParseSenderInfo(e.FromRaw); own[addr] && !m.sentToSelf(e, addr, own) {
			e.IsAuthored = true
		}
	}
}

// sentToSelf reports whether e went from one of the user's accounts to another:
// its sender is not an address of the account it is in, and nobody but the user
// was written to.
func (m *tuiModel) sentToSelf(e *email.Email, sender string, own map[string]bool) bool {
	account := e.Account
	if account == "" {
		account = m.activeAccountName()
	}
	for _, a := range m.cfg.OwnAddressSources() {
		if a.Address == sender && slices.ContainsFunc(a.Sources, func(s cfg_g.OwnSource) bool { return s.Account == account }) {
			return false
		}
	}
	for _, list := range []string{e.ToRaw, e.CcRaw} {
		addrs, _ := email.ParseAddresses(list)
		for _, a := range addrs {
			if !own[strings.ToLower(a.Address)] {
				return false
			}
		}
	}
	return true
}
