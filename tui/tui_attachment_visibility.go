package tui

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/fileformat"
)

// Hiding a part affects the attachment list only. The original EML is
// still the source of truth for export, transfer, forwarding and verification.
type attachmentVisibility struct {
	Format int             `json:"format"`
	Hidden map[string]bool `json:"hidden"`
}

func (m *tuiModel) attachmentCache() (cachedir.Account, error) {
	if isUnifiedInbox(m.currentF) {
		row := m.findEmailByID(m.currentEmailID())
		if row == nil || row.Account == "" {
			return cachedir.Account{}, errors.New("unknown attachment account")
		}
		if acc, err := m.accountForAttachment(row); err == nil {
			return acc, nil
		}
		return cachedir.Account{}, errors.New("cannot resolve attachment account")
	}
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	if cfg == nil || cfg.AccountCache.IsZero() {
		return cachedir.Account{}, errors.New("missing account cache")
	}
	return cfg.AccountCache, nil
}

func (m *tuiModel) accountForAttachment(row *email.Email) (cachedir.Account, error) {
	_, cfg, err := m.seedAccount(row)
	if err != nil {
		return cachedir.Account{}, err
	}
	if cfg == nil || cfg.AccountCache.IsZero() {
		return cachedir.Account{}, errors.New("missing account cache")
	}
	return cfg.AccountCache, nil
}

func (m *tuiModel) visibilityPath(account cachedir.Account) string {
	stem := sha256.Sum256([]byte(m.attachmentOwner))
	return filepath.Join(account.Path(), "hidden_attachments", fmt.Sprintf("%x-%x.json", stem, m.attachmentOriginal))
}

func readVisibility(path string) (attachmentVisibility, error) {
	state := attachmentVisibility{Format: fileformat.Current, Hidden: make(map[string]bool)}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, err
	}
	if state.Hidden == nil {
		return state, errors.New("invalid attachment visibility")
	}
	return state, fileformat.Check(path, state.Format)
}

// MIME attachment ordinals disambiguate repeated names and repeated data.
// The data check protects against different rendered entities for one EML.
func (m *tuiModel) visibleParts(account cachedir.Account, parts []email.Attachment) []email.Attachment {
	m.attachmentKeys = nil
	state, err := readVisibility(m.visibilityPath(account))
	if err != nil {
		m.err = err
		m.showError = true
		return parts
	}
	visible := make([]email.Attachment, 0, len(parts))
	for i, part := range parts {
		key := fmt.Sprintf("%d-%x", i, sha256.Sum256(part.Data))
		if !state.Hidden[key] {
			m.attachmentKeys = append(m.attachmentKeys, key)
			visible = append(visible, part)
		}
	}
	return visible
}

func (m *tuiModel) applyAttachmentDeletions() {
	if len(m.attachmentDeleted) == 0 {
		return
	}
	if m.isDryRun() || m.messageRefusesChanges(m.currentEmailID()) || m.isReadOnly() {
		m.saveStatus = "Read-only or dry-run: attachments unchanged"
		m.saveStatusTime = time.Now()
		return
	}
	if err := m.hideSelectedParts(); err != nil {
		m.err = fmt.Errorf("attachments unchanged: %w", err)
		m.showError = true
		return
	}
	var visible []email.Attachment
	var keys []string
	for i, part := range m.attachments {
		if !m.attachmentDeleted[i] {
			visible = append(visible, part)
			keys = append(keys, m.attachmentKeys[i])
		}
	}
	m.attachments, m.attachmentKeys = visible, keys
	m.saveStatus = fmt.Sprintf("Hid %d attachment(s) locally", len(m.attachmentDeleted))
	m.saveStatusTime = time.Now()
	m.attachmentDeleted = nil
	m.detailVpDirty = true
}

func (m *tuiModel) hideSelectedParts() error {
	id := m.currentEmailID()
	if m.attachmentOwner == "" || m.attachmentOwner != m.ownerKey(id) || len(m.attachmentKeys) != len(m.attachments) {
		return errors.New("message selection changed")
	}
	account, err := m.attachmentCache()
	if err != nil {
		return err
	}
	release, err := dirlock.Guard(account.Path())
	defer release()
	if err != nil {
		return err
	}
	raw, err := msg.Read(account, id)
	if err != nil {
		return err
	}
	if sha256.Sum256(raw) != m.attachmentOriginal {
		return errors.New("message changed, reopen it")
	}
	path := m.visibilityPath(account)
	state, err := readVisibility(path)
	if err != nil {
		return err
	}
	for i := range m.attachmentDeleted {
		if i < 0 || i >= len(m.attachmentKeys) || m.attachmentKeys[i] == "" {
			return errors.New("invalid attachment position")
		}
		state.Hidden[m.attachmentKeys[i]] = true
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return dirlock.AtomicWrite(path, data, 0600)
}
