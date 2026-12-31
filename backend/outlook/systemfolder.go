package outlook

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/sarielhp/feral/label"
)

// wellKnownNames are the names by which Graph finds a mailbox's system folders
// whatever they are called, which depends on the mailbox's language.
var wellKnownNames = map[label.Role]string{
	label.RoleInbox:   "inbox",
	label.RoleArchive: "archive",
	label.RoleDrafts:  "drafts",
	label.RoleSent:    "sentitems",
	label.RoleSpam:    "junkemail",
	label.RoleTrash:   "deleteditems",
}

// SystemFolder is the folder Graph keeps for role. A mailbox may hold a Trash
// or a Spam of the user's beside it; those are ordinary folders.
func (c *client) SystemFolder(role label.Role) (label.Folder, error) {
	name, ok := wellKnownNames[role]
	if !ok {
		return label.Folder{}, label.NoSystemFolder(role)
	}
	if err := c.init(); err != nil {
		return label.Folder{}, err
	}
	c.folderMu.Lock()
	known, ok := c.systemFolders[role]
	c.folderMu.Unlock()
	if ok {
		return known, nil
	}
	found, err := c.fetchWellKnown(name)
	if errors.Is(err, errFolderNotFound) {
		return label.Folder{}, label.NoSystemFolder(role)
	}
	if err != nil {
		return label.Folder{}, fmt.Errorf("finding the %s folder: %w", role, err)
	}
	c.folderMu.Lock()
	defer c.folderMu.Unlock()
	if c.systemFolders == nil {
		c.systemFolders = make(map[label.Role]label.Folder)
	}
	c.systemFolders[role] = found
	return found, nil
}

// fetchWellKnown asks Graph for a system folder by its well-known name. All of
// them sit at the top level, so the display name is the full path.
func (c *client) fetchWellKnown(name string) (label.Folder, error) {
	resp, err := c.client.Get("https://graph.microsoft.com/v1.0/me/mailFolders/" + name + "?$select=id,displayName")
	if err != nil {
		return label.Folder{}, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode == http.StatusNotFound {
		return label.Folder{}, errFolderNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return label.Folder{}, fmt.Errorf("status %d: %s", resp.StatusCode, readErrorBody(resp.Body))
	}
	var folder graphFolder
	if err := decodeGraphAnswer(resp, "system folder", &folder); err != nil {
		return label.Folder{}, err
	}
	if folder.ID == "" || folder.DisplayName == "" {
		return label.Folder{}, errors.New("the server's answer names no folder")
	}
	return label.FromServer(folder.DisplayName), nil
}

// spamFolder is the account's spam folder, for reading it and filing in it.
func (c *client) spamFolder() (string, error) {
	spam, differs, err := c.spamAndSetting()
	if err != nil {
		return "", err
	}
	if differs {
		c.spamWarning.Do(func() {
			c.rep.Warnf("spam_folder is %q, but the server's spam folder is %q, which is used\n", c.account.SpamFolder, spam)
		})
	}
	return spam.String(), nil
}

// spamFolderToEmpty is the spam folder, unless the configuration names another
// folder the account has: what is deleted from it is gone for good.
func (c *client) spamFolderToEmpty() (string, error) {
	spam, differs, err := c.spamAndSetting()
	if err != nil {
		return "", err
	}
	if differs {
		return "", label.SpamSettingConflict(c.account.SpamFolder, spam)
	}
	return spam.String(), nil
}

// spamAndSetting is the spam folder, and whether spam_folder names another
// folder the account has. A setting that names none is a default that does not
// fit this mailbox.
func (c *client) spamAndSetting() (label.Folder, bool, error) {
	spam, err := c.SystemFolder(label.RoleSpam)
	configured := c.account.SpamFolder
	if err != nil || configured == "" || strings.EqualFold(configured, spam.String()) {
		return spam, false, err
	}
	_, err = c.getFolderID(configured)
	var nested *label.NestedOnlyError
	if errors.Is(err, errFolderNotFound) || errors.As(err, &nested) {
		return spam, false, nil
	}
	return spam, err == nil, err
}
