package contacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/email"

	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
)

// HistoryBook stores harvested communication history with interaction frequency and recency.
type HistoryBook struct {
	Updated time.Time       `json:"updated"`
	Entries []ScoredContact `json:"entries"`
}

// NewHistoryBook returns an empty HistoryBook.
func NewHistoryBook() *HistoryBook {
	return &HistoryBook{
		Updated: time.Now().UTC(),
		Entries: []ScoredContact{},
	}
}

// DefaultHistoryPath returns the file path to suggested_contacts.json in the cache directory.
func DefaultHistoryPath(config *cfg_g.Config) string {
	// CacheRoot is always the root. This used to guess, from the directory
	// names, whether it had been handed the root or an account's directory,
	// because both arrived in the same field.
	if config != nil && config.CacheRoot != "" {
		return filepath.Join(filepath.Clean(config.CacheRoot), "suggested_contacts.json")
	}
	cacheDir, err := cfg_g.UserCacheDir()
	if err != nil {
		return "suggested_contacts.json"
	}
	return filepath.Join(cacheDir, "suggested_contacts.json")
}

// LoadHistory reads suggested_contacts.json, returning an empty HistoryBook if not found.
func LoadHistory(path string) (*HistoryBook, error) {
	return loadJSONFile(path, "history", NewHistoryBook)
}

// SaveHistory replaces suggested_contacts.json whole, as a harvest does, a
// damaged one included. A change to what is there goes through updateHistory.
func SaveHistory(path string, hb *HistoryBook) error {
	return withHistoryLock(path, func() error { return writeHistory(path, hb) })
}

// updateHistory applies change to the history under its lock and saves it if
// change says it did anything. The file is read once the lock is held: every
// send and archive updates it, and two at once each saved the copy it had read,
// losing the other's addresses.
func updateHistory(path string, change func(*HistoryBook) bool) error {
	return withHistoryLock(path, func() error {
		hb, err := LoadHistory(path)
		if err != nil || !change(hb) {
			return err
		}
		return writeHistory(path, hb)
	})
}

func withHistoryLock(path string, act func() error) error {
	if cfg_g.LocalWritesForbidden() {
		return fmt.Errorf("history %s: %w", path, cfg_g.ErrLocalWriteForbidden)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("failed to create directory for %s: %w", path, err)
	}
	release, err := dirlock.GuardFile(path)
	if err != nil {
		return fmt.Errorf("lock history %s: %w", path, err)
	}
	defer release()
	return act()
}

func writeHistory(path string, hb *HistoryBook) error {
	hb.Updated = time.Now().UTC()
	data, err := json.MarshalIndent(hb, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to serialize history: %w", err)
	}
	if err := dirlock.AtomicWrite(path, data, 0o600); err != nil {
		return fmt.Errorf("failed to commit history file %s: %w", path, err)
	}
	return nil
}

// recordInHistory runs record over the history's entries by address and saves.
// The history only ranks suggestions, so a failure is logged, never returned to
// the send or archive that caused it.
func recordInHistory(path string, record func(byAddress map[string]*ScoredContact)) {
	err := updateHistory(path, func(hb *HistoryBook) bool {
		byAddress := make(map[string]*ScoredContact, len(hb.Entries))
		for i := range hb.Entries {
			byAddress[strings.ToLower(hb.Entries[i].PrimaryEmail())] = &hb.Entries[i]
		}
		record(byAddress)
		entries := make([]ScoredContact, 0, len(byAddress))
		for _, e := range byAddress {
			entries = append(entries, *e)
		}
		hb.Entries = entries
		return true
	})
	if err != nil && !errors.Is(err, cfg_g.ErrLocalWriteForbidden) {
		slog.Warn("contacts history not updated", slog.Any("error", err))
	}
}

// purgeAddresses drops the entries of the given lower-cased addresses.
func purgeAddresses(path string, addresses map[string]bool) error {
	return updateHistory(path, func(hb *HistoryBook) bool {
		before := len(hb.Entries)
		hb.Entries = slices.DeleteFunc(hb.Entries, func(e ScoredContact) bool {
			return addresses[strings.ToLower(e.PrimaryEmail())]
		})
		return len(hb.Entries) != before
	})
}

// PurgeAddress removes an email from suggested_contacts.json.
func PurgeAddress(path string, email string) error {
	return purgeAddresses(path, map[string]bool{strings.ToLower(strings.TrimSpace(email)): true})
}

// HarvestFromMessageStream parses email headers and updates candidate frequencies.
func HarvestFromMessageStream(r io.Reader, isSent, isArchived bool, blacklist map[string]bool, source string, targetMap map[string]*ScoredContact) error {
	msgParsed, err := mail.ReadMessage(r)
	if err != nil {
		return err
	}

	// Mailing list check: skip automated list traffic
	if isMailingList(msgParsed.Header) {
		return nil
	}

	msgDate, _ := msgParsed.Header.Date()

	var headerVals []string
	if isSent {
		if to := msgParsed.Header.Get("To"); to != "" {
			headerVals = append(headerVals, to)
		}
		if cc := msgParsed.Header.Get("Cc"); cc != "" {
			headerVals = append(headerVals, cc)
		}
	} else {
		if from := msgParsed.Header.Get("From"); from != "" {
			headerVals = append(headerVals, from)
		}
	}

	for _, h := range headerVals {
		addrs, err := email.ParseAddresses(h)
		if err != nil {
			continue
		}
		for _, a := range addrs {
			recordAddress(a, isSent, isArchived, blacklist, source, msgDate, targetMap)
		}
	}

	return nil
}

func isMailingList(hdr mail.Header) bool {
	if hdr.Get("List-Id") != "" || hdr.Get("List-Unsubscribe") != "" || hdr.Get("List-Post") != "" {
		return true
	}
	precedence := strings.ToLower(hdr.Get("Precedence"))
	if precedence == "list" || precedence == "bulk" {
		return true
	}
	return hdr.Get("Mailing-List") != ""
}

func recordAddress(a *mail.Address, isSent, isArchived bool, blacklist map[string]bool, source string, msgDate time.Time, targetMap map[string]*ScoredContact) {
	if a == nil || a.Address == "" {
		return
	}
	email := strings.ToLower(strings.TrimSpace(a.Address))
	if isAutomatedAddress(email) || isBlacklisted(email, blacklist) {
		return
	}

	name := strings.TrimSpace(a.Name)
	existing, found := targetMap[email]
	if !found {
		existing = &ScoredContact{
			Contact: Contact{
				ID:     fmt.Sprintf("harvest:%s", email),
				Name:   name,
				Emails: []string{email},
				Source: source,
			},
			IsSent:     isSent,
			IsArchived: isArchived,
		}
		targetMap[email] = existing
	}

	if existing.Name == "" && name != "" {
		existing.Name = name
	}
	if isSent {
		existing.IsSent = true
	}
	if isArchived {
		existing.IsArchived = true
	}
	existing.Frequency++
	if !msgDate.IsZero() && msgDate.After(existing.LastSeen) {
		existing.LastSeen = msgDate
	}
}

func isAutomatedAddress(email string) bool {
	if !strings.Contains(email, "@") {
		return true
	}
	parts := strings.Split(email, "@")
	user := parts[0]

	ignoredPrefixes := []string{
		"no-reply", "noreply", "donotreply", "do-not-reply",
		"notifications", "notification", "mailer-daemon",
		"postmaster", "bounce", "bounces", "system", "automated",
	}

	for _, p := range ignoredPrefixes {
		if strings.HasPrefix(user, p) {
			return true
		}
	}
	return false
}

// HarvestAccountCache scans all cached messages in an account directory into the target map.
func HarvestAccountCache(account cachedir.Account, accountName string, blacklist []string, targetMap map[string]*ScoredContact) (int, error) {
	downloadDir := account
	if _, err := os.Stat(downloadDir.Path()); os.IsNotExist(err) {
		return 0, nil
	}

	bMap := make(map[string]bool, len(blacklist))
	for _, b := range blacklist {
		bMap[strings.ToLower(strings.TrimSpace(b))] = true
	}

	sentIDs := loadFolderIDs(downloadDir, []string{"[Gmail]/Sent Mail", "Sent", "Sent Items", "sent"})
	arcIDs := loadFolderIDs(downloadDir, []string{"[Gmail]/All Mail", "Archive", "archive"})
	source := fmt.Sprintf("harvest:%s", accountName)
	count := 0

	msg.ForEachID(downloadDir, func(id email.ID) bool {
		isSent := sentIDs[id]
		isArchived := arcIDs[id]
		err := msg.WithReader(downloadDir, id, func(r io.Reader) error {
			return HarvestFromMessageStream(r, isSent, isArchived, bMap, source, targetMap)
		})
		if err == nil {
			count++
		}
		return false
	})

	return count, nil
}

func loadFolderIDs(downloadDir cachedir.Account, candidateFolders []string) map[email.ID]bool {
	idMap := make(map[email.ID]bool)
	for _, folder := range candidateFolders {
		ids, err := folderindex.IDs(downloadDir, folder)
		if err == nil && len(ids) > 0 {
			for _, id := range ids {
				idMap[id] = true
			}
		}
	}
	return idMap
}

// RecordSentRecipients records recipients of an outbound email into suggestion history.
func RecordSentRecipients(config *cfg_g.Config, rawBytes []byte) {
	if len(rawBytes) == 0 {
		return
	}
	msgParsed, err := mail.ReadMessage(bytes.NewReader(rawBytes))
	if err != nil {
		return
	}

	var blacklist map[string]bool
	if config != nil {
		blacklist = make(map[string]bool, len(config.Policy.Blacklist))
		for _, b := range config.Policy.Blacklist {
			blacklist[strings.ToLower(strings.TrimSpace(b))] = true
		}
	}

	var recipients []string
	if to := msgParsed.Header.Get("To"); to != "" {
		recipients = append(recipients, to)
	}
	if cc := msgParsed.Header.Get("Cc"); cc != "" {
		recipients = append(recipients, cc)
	}

	var addrs []*mail.Address
	for _, r := range recipients {
		if parsed, err := email.ParseAddresses(r); err == nil {
			addrs = append(addrs, parsed...)
		}
	}
	if len(addrs) == 0 {
		return
	}
	now := time.Now().UTC()
	recordInHistory(DefaultHistoryPath(config), func(byAddress map[string]*ScoredContact) {
		for _, a := range addrs {
			recordAddress(a, true, false, blacklist, "outbound:sent", now, byAddress)
		}
	})
}

// RecordArchivedSender records the sender of an archived message into suggestion history.
func RecordArchivedSender(config *cfg_g.Config, downloadDir cachedir.Account, messageID email.ID) {
	if messageID == "" {
		return
	}
	data, err := msg.Read(downloadDir, messageID)
	if err != nil {
		return
	}
	msgParsed, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		return
	}
	if isMailingList(msgParsed.Header) {
		return
	}

	fromHdr := msgParsed.Header.Get("From")
	if fromHdr == "" {
		return
	}
	addr, err := email.ParseAddress(fromHdr)
	if err != nil || addr == nil || addr.Address == "" {
		return
	}

	var blacklist map[string]bool
	if config != nil {
		blacklist = make(map[string]bool, len(config.Policy.Blacklist))
		for _, b := range config.Policy.Blacklist {
			blacklist[strings.ToLower(strings.TrimSpace(b))] = true
		}
	}

	recordInHistory(DefaultHistoryPath(config), func(byAddress map[string]*ScoredContact) {
		recordAddress(addr, false, true, blacklist, "archive", time.Now().UTC(), byAddress)
	})
}

// PurgeMessageSenders purges the senders of the specified cached messages from suggestion history.
func PurgeMessageSenders(config *cfg_g.Config, downloadDir cachedir.Account, messageIDs []email.ID) {
	if len(messageIDs) == 0 {
		return
	}
	purgedMap := make(map[string]bool)
	for _, id := range messageIDs {
		data, err := msg.Read(downloadDir, id)
		if err != nil {
			continue
		}
		parsed, err := mail.ReadMessage(bytes.NewReader(data))
		if err != nil {
			continue
		}
		addr, err := email.ParseAddress(parsed.Header.Get("From"))
		if err == nil && addr != nil && addr.Address != "" {
			purgedMap[strings.ToLower(strings.TrimSpace(addr.Address))] = true
		}
	}

	if len(purgedMap) == 0 {
		return
	}

	if err := purgeAddresses(DefaultHistoryPath(config), purgedMap); err != nil && !errors.Is(err, cfg_g.ErrLocalWriteForbidden) {
		slog.Warn("senders stay in the contacts history", slog.Any("error", err))
	}
}
