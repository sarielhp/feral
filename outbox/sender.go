package outbox

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cfg_acc"
)

// SenderFor identifies the principal, independent of an account rename or
// password rotation. Store a digest so service URLs stay out of listings.
func SenderFor(acc cfg_acc.AccountConfig) string {
	fields := []string{strings.ToLower(acc.Type), acc.Username, acc.GetSendAddress(), acc.SessionURL, acc.IMAPHost}
	encoded, _ := json.Marshal(fields)
	return fmt.Sprintf("%x", sha256.Sum256(encoded))
}

// HoldAccount sets aside queued and scheduled mail before removing its
// sender. A later account with the same name inherits no permission to send.
func HoldAccount(dir, name string) (int, error) {
	release, err := dirlock.Guard(dir)
	defer release()
	if err != nil {
		return 0, err
	}
	items, err := List(dir)
	if err != nil {
		return 0, err
	}
	held := 0
	for _, item := range items {
		if item.TooNew() {
			return held, fmt.Errorf("cannot check the sender of newer outbox entry %q", item.ID)
		}
		if !strings.EqualFold(item.Account, name) {
			continue
		}
		if err := Hold(dir, item.ID); err != nil {
			return held, err
		}
		held++
	}
	return held, nil
}

// RetryAs binds a held entry to the current owner of its canonical name.
// Only an explicit user retry may change that binding.
func RetryAs(dir, id string, acc cfg_acc.AccountConfig) error {
	id = sanitizeID(id)
	item, home, err := readMeta(dir, id)
	if err != nil {
		return err
	}
	if home != heldDir(dir) || item.Account == "" || !strings.EqualFold(item.Account, acc.Name) {
		return fmt.Errorf("outbox entry %q is not held for %q", id, acc.Name)
	}
	item.Sender = SenderFor(acc)
	if err := writeMeta(home, id, *item); err != nil {
		return err
	}
	return Release(dir, id)
}
