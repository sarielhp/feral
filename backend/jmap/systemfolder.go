package jmap

import (
	"errors"
	"fmt"

	"git.sr.ht/~rockorager/go-jmap"
	"github.com/sarielhp/feral/label"
)

// SystemFolder is the mailbox the server gives role, else the one with a
// conventional name.
func (c *client) SystemFolder(role label.Role) (label.Folder, error) {
	if err := c.init(); err != nil {
		return label.Folder{}, err
	}
	configured := ""
	if role == label.RoleSpam {
		configured = c.account.SpamFolder
	}
	boxes := c.mailboxes()
	folder, err := label.FindSystemFolder(role, boxes.items(), configured)
	if err != nil || role != label.RoleSpam {
		return folder, err
	}
	id := boxes.ids[folder.String()]
	c.initMu.Lock()
	defer c.initMu.Unlock()
	if id == "" || id != c.mailboxID[folder.String()] || (c.confirmedSpam != "" && id != c.confirmedSpam) {
		return label.Folder{}, fmt.Errorf("JMAP spam mailbox changed, please confirm it again")
	}
	c.confirmedSpam = id
	return folder, nil
}

func (boxes mailboxSnapshot) items() []label.Item {
	items := make([]label.Item, 0, len(boxes.ids))
	for path, id := range boxes.ids {
		items = append(items, label.Item{FullName: path, Role: boxes.roles[id]})
	}
	return items
}

// spamFolder is the account's spam folder, for reading it and filing in it.
func (c *client) spamFolder() (string, error) {
	spam, err := c.SystemFolder(label.RoleSpam)
	if err != nil {
		return "", err
	}
	if c.spamSettingDiffers(spam) {
		c.spamWarning.Do(func() {
			c.rep.Warnf("spam_folder is %q, but the server's spam folder is %q, which is used\n", c.account.SpamFolder, spam)
		})
	}
	return spam.String(), nil
}

// spamFolderToEmpty is the spam folder, unless the configuration names another
// mailbox the account has: what is deleted from it is gone for good.
func (c *client) spamFolderToEmpty() (jmap.ID, error) {
	spam, err := c.SystemFolder(label.RoleSpam)
	if err != nil {
		return "", err
	}
	if c.spamSettingDiffers(spam) {
		return "", label.SpamSettingConflict(c.account.SpamFolder, spam)
	}
	c.initMu.Lock()
	defer c.initMu.Unlock()
	if c.confirmedSpam != c.mailboxID[spam.String()] {
		return "", fmt.Errorf("JMAP spam mailbox changed before deletion")
	}
	return c.confirmedSpam, nil
}

func (c *client) spamSettingDiffers(spam label.Folder) bool {
	if c.account.SpamFolder == "" {
		return false
	}
	configured, err := c.findMailboxID(c.account.SpamFolder)
	if err != nil {
		return !errors.Is(err, errMailboxNotFound)
	}
	return configured != c.mailboxes().ids[spam.String()]
}
