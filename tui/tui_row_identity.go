package tui

import (
	"strings"

	"github.com/sarielhp/feral/email"
)

// A backend ID belongs to one account. Scoped keys live only in the
// model's maps and tagged selections. Neither a backend nor a cache sees
// the separator, which cannot occur in a backend message file name.
func scopedID(account string, id email.ID) email.ID {
	if account == "" || id == "" {
		return id
	}
	return email.ID(account + "\x00" + string(id))
}

func splitScope(key email.ID) (string, email.ID) {
	account, id, ok := strings.Cut(string(key), "\x00")
	if !ok {
		return "", key
	}
	return account, email.ID(id)
}

func (m *tuiModel) rowKey(row email.Email) email.ID {
	if !isUnifiedInbox(m.currentF) {
		return row.ID
	}
	return scopedID(row.Account, row.ID)
}

func (m *tuiModel) scopedSelection(id email.ID) email.ID {
	if !isUnifiedInbox(m.currentF) {
		return id
	}
	if account, _ := splitScope(id); account != "" {
		return id
	}
	if row := m.findEmailByID(id); row != nil {
		return m.rowKey(*row)
	}
	return id
}

func (p actionPlan) key(id email.ID) email.ID {
	if p.unified() {
		return scopedID(p.accounts[id], id)
	}
	return id
}

// ownerKey also distinguishes ordinary folders on different accounts.
// Keeping it with an asynchronous result prevents a late reply from
// replacing a different message with the same backend ID.
func (m *tuiModel) ownerKey(id email.ID) email.ID {
	if isUnifiedInbox(m.currentF) {
		return m.scopedSelection(id)
	}
	return scopedID(m.currentMessageAccountName(), id)
}

func (m *tuiModel) findEmailByID(key email.ID) *email.Email {
	account, id := splitScope(key)
	if account == "" && isUnifiedInbox(m.currentF) {
		if m.mode == modeDetail && id == m.openID && m.openAccount != "" {
			account = m.openAccount
		} else if m.eIdx >= 0 && m.eIdx < len(m.emails) && m.emails[m.eIdx].ID == id {
			return &m.emails[m.eIdx]
		}
	}
	for _, rows := range [][]email.Email{m.emails, m.rawEmails} {
		var match *email.Email
		for i := range rows {
			row := &rows[i]
			if row.ID != id || (account != "" && row.Account != account) {
				continue
			}
			if match != nil && row.Account != match.Account {
				return nil
			}
			match = row
		}
		if match != nil {
			return match
		}
	}
	return nil
}
