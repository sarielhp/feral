package mailclient

import (
	"errors"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// VerifiedDeleter compares the uploaded digests under the source rewrite lock.
// A decorator that cannot carry them through must refuse removal.
type VerifiedDeleter interface {
	DeleteVerified([]email.ID, label.Folder, map[email.ID]string) error
}

// DeleteVerified enforces read-only mode and reconciles confirmed deletions.
func (c *CheckingMailClient) DeleteVerified(ids []email.ID, folder label.Folder, hashes map[email.ID]string) error {
	if Refuses(c) {
		return ErrReadOnlyOperationBlocked
	}
	d, ok := c.Delegate.(VerifiedDeleter)
	if !ok {
		return errors.New("source cannot verify uploaded bytes during removal")
	}
	return c.reconcileDeletion(ids, d.DeleteVerified(ids, folder, hashes))
}

// DeleteVerified records the deletion in the in-memory test client.
func (m *MockMailClient) DeleteVerified(ids []email.ID, folder label.Folder, _ map[email.ID]string) error {
	return m.DeleteMessages(ids, folder)
}
