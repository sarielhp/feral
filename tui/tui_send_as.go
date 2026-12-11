package tui

import (
	"net/mail"
	"os/user"
	"strings"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"

	tea "github.com/charmbracelet/bubbletea"
)

// accountRow is one row of the F3 account picker: an account's primary
// row, or -- in compose only -- one of its send-as addresses.
// sendAs is nil on a primary row.
type accountRow struct {
	account int
	sendAs  *cfg_acc.SendAsAddress
}

// inComposePicker reports whether the picker is the compose screen's:
// only there do send-as rows appear. The index view's F3 switches the
// browsed account and lists accounts alone.
func (m *tuiModel) inComposePicker() bool {
	return m.mode == modeCompose && m.compose != nil
}

// accountRows is the picker's rows in order: each account, with its
// send-as addresses under it in compose.
func (m *tuiModel) accountRows() []accountRow {
	accounts := m.getAccounts()
	rows := make([]accountRow, 0, len(accounts))
	for i := range accounts {
		rows = append(rows, accountRow{account: i})
		if !m.inComposePicker() {
			continue
		}
		for j := range accounts[i].SendAs {
			sa := &accounts[i].SendAs[j]
			addr := strings.TrimSpace(sa.Address)
			if addr == "" || strings.EqualFold(addr, accounts[i].GetSendAddress()) {
				continue
			}
			rows = append(rows, accountRow{account: i, sendAs: sa})
		}
	}
	return rows
}

// initialAccountCursor is the picker's starting row: the compose
// session's current From (its send-as row when it is one), else the
// active account's primary row.
func (m *tuiModel) initialAccountCursor() int {
	rows := m.accountRows()
	if len(rows) == 0 {
		return 0
	}
	idx := m.activeAccountIndex()
	if m.inComposePicker() {
		if addr, err := email.ParseAddress(m.compose.From); err == nil {
			accounts := m.getAccounts()
			for ri, row := range rows {
				if row.account != idx {
					continue
				}
				if row.sendAs != nil && strings.EqualFold(row.sendAs.Address, addr.Address) {
					return ri
				}
				if row.sendAs == nil && strings.EqualFold(accounts[idx].GetSendAddress(), addr.Address) {
					return ri
				}
			}
		}
	}
	for ri, row := range rows {
		if row.account == idx && row.sendAs == nil {
			return ri
		}
	}
	return min(idx, len(rows)-1)
}

// accountRowAt is the picker's row cursor names.
func (m *tuiModel) accountRowAt(rowIdx int) (accountRow, bool) {
	rows := m.accountRows()
	if rowIdx < 0 || rowIdx >= len(rows) {
		return accountRow{}, false
	}
	return rows[rowIdx], true
}

// primaryRowForAccount is the row index of an account's primary row, for
// the picker's digit keys, which name accounts, not rows.
func (m *tuiModel) primaryRowForAccount(accIdx int) (int, bool) {
	for ri, row := range m.accountRows() {
		if row.account == accIdx && row.sendAs == nil {
			return ri, true
		}
	}
	return 0, false
}

// switchAccountRow picks the row the cursor names: in compose, that
// account sending as that row's address (its primary on a primary row);
// in the index, that account browsed.
func (m *tuiModel) switchAccountRow(rowIdx int) (tea.Model, tea.Cmd) {
	row, ok := m.accountRowAt(rowIdx)
	m.accountOverlayOpen = false
	if !ok {
		return m, nil
	}
	if m.mode == modeCompose && m.compose != nil {
		return m.switchComposeToRow(row)
	}
	return m.switchAccountByIndex(row.account)
}

// formatFromHeaderFor is a From header with the given name and address,
// falling back to the OS user's name when name is empty (as
// formatFromHeader always has) and to cfg's username when address is.
func formatFromHeaderFor(cfg *cfg_g.Config, name, addr string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		if currUser, err := user.Current(); err == nil && strings.TrimSpace(currUser.Name) != "" {
			name = currUser.Name
		}
	}
	addr = strings.TrimSpace(addr)
	if addr == "" && cfg != nil {
		addr = cfg.Username
	}
	if addr == "" {
		return ""
	}
	return email.FormatAddress(name, addr)
}

func formatFromHeaderForSendAs(acc cfg_acc.AccountConfig, cfg *cfg_g.Config, sa *cfg_acc.SendAsAddress) string {
	if sa == nil {
		return formatFromHeader(acc, cfg)
	}
	name := sa.Name
	if strings.TrimSpace(name) == "" {
		name = acc.GetSenderName()
	}
	return formatFromHeaderFor(cfg, name, sa.Address)
}

// sendAsFromHeaders is an account's send-as entry a message's
// headers name: the first named by To, then Cc, then Delivered-To.
func sendAsFromHeaders(acc cfg_acc.AccountConfig, hdr mail.Header) (cfg_acc.SendAsAddress, bool) {
	for _, name := range []string{"To", "Cc", "Delivered-To"} {
		addrs, err := email.ParseAddresses(hdr.Get(name))
		if err != nil {
			continue
		}
		bare := make([]string, 0, len(addrs))
		for _, a := range addrs {
			bare = append(bare, a.Address)
		}
		if sa, ok := acc.SendAsAmong(bare); ok {
			return sa, true
		}
	}
	return cfg_acc.SendAsAddress{}, false
}

func (m *tuiModel) accountIndexByName(name string) (int, bool) {
	for i, acc := range m.getAccounts() {
		if strings.EqualFold(acc.Name, name) {
			return i, true
		}
	}
	return 0, false
}

func (m *tuiModel) clientAccountIndex(client mailclient.MailClient) (int, bool) {
	if client == nil || client.Config() == nil {
		return 0, false
	}
	return m.accountIndexByName(string(client.Config().SelectedAccount))
}

// fromForHeaders picks the From for a reply or forward of a message with
// these headers: the first preferred account one of whose send-as
// addresses the original was sent to, sending as that address; else the
// first preferred account's primary address. Accounts not preferred are
// then tried in order, so a message that arrived at another account's
// alias is answered from it.
func (m *tuiModel) fromForHeaders(hdr mail.Header, preferred ...int) (cfg_acc.AccountConfig, int, string) {
	accounts := m.getAccounts()
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	var order []int
	seen := map[int]bool{}
	add := func(idx int) {
		if idx >= 0 && idx < len(accounts) && !seen[idx] {
			seen[idx] = true
			order = append(order, idx)
		}
	}
	for _, idx := range preferred {
		add(idx)
	}
	for i := range accounts {
		add(i)
	}
	for _, idx := range order {
		if sa, ok := sendAsFromHeaders(accounts[idx], hdr); ok {
			entry := sa
			return accounts[idx], idx, formatFromHeaderForSendAs(accounts[idx], cfg, &entry)
		}
	}
	if len(preferred) > 0 && preferred[0] >= 0 && preferred[0] < len(accounts) {
		idx := preferred[0]
		return accounts[idx], idx, formatFromHeader(accounts[idx], cfg)
	}
	if len(accounts) > 0 {
		return accounts[0], 0, formatFromHeader(accounts[0], cfg)
	}
	return cfg_acc.AccountConfig{}, 0, ""
}

// sendAsReplyFrom is fromForHeaders for a reply: the active account
// first, then the account holding the original message.
func (m *tuiModel) sendAsReplyFrom(hdr mail.Header, activeIdx int, origClient mailclient.MailClient) (cfg_acc.AccountConfig, int, string) {
	preferred := []int{activeIdx}
	if idx, ok := m.clientAccountIndex(origClient); ok {
		preferred = append(preferred, idx)
	}
	return m.fromForHeaders(hdr, preferred...)
}

// standaloneFrom is a standalone compose session's initial From: the
// caller's chosen From when it gave one, else the active account's.
func (m *tuiModel) standaloneFrom(activeAcc cfg_acc.AccountConfig, cfg *cfg_g.Config) string {
	if strings.TrimSpace(m.composeOpts.From) != "" {
		return m.composeOpts.From
	}
	return formatFromHeader(activeAcc, cfg)
}

// resumedDraftFrom is a resumed draft's From: the draft's own, kept when
// it is still an address the account may send from (its primary or a
// send-as address); a draft written from a login username the account
// no longer sends as is reset to the primary, as it was before drafts
// could carry a send-as choice.
func resumedDraftFrom(draftFrom string, acc cfg_acc.AccountConfig, cfg *cfg_g.Config) string {
	if strings.TrimSpace(draftFrom) != "" {
		if addr, err := email.ParseAddress(draftFrom); err == nil {
			for _, cand := range acc.FromAddresses() {
				if strings.EqualFold(cand, addr.Address) {
					return draftFrom
				}
			}
		}
	}
	return formatFromHeader(acc, cfg)
}
