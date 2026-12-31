package label

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Role is what a system folder is for. The values are JMAP's (RFC 8621), which
// IMAP's special-use attributes spell the same way.
type Role string

// The roles feral looks folders up by.
const (
	RoleInbox   Role = "inbox"
	RoleArchive Role = "archive"
	RoleDrafts  Role = "drafts"
	RoleSent    Role = "sent"
	RoleSpam    Role = "junk"
	RoleTrash   Role = "trash"
)

// String is the role as a user calls it.
func (r Role) String() string {
	if r == RoleSpam {
		return "spam"
	}
	return string(r)
}

// ErrNoSystemFolder reports that an account has no folder for a role. It is
// never answered with a guess: mail filed under a guessed name goes to a
// folder nobody looks in, or into the wrong one to be emptied.
var ErrNoSystemFolder = errors.New("no such system folder")

// conventionalNames are the names a system folder usually has, for a server
// that does not say which folder is which.
var conventionalNames = map[Role][]string{
	RoleInbox:   {"Inbox"},
	RoleArchive: {"Archive"},
	RoleDrafts:  {"Drafts", "Draft"},
	RoleSent:    {"Sent", "Sent Items", "Sent Messages", "Sent Mail"},
	RoleSpam:    {"Spam", "Junk", "Junk Email", "Junk E-mail"},
	RoleTrash:   {"Trash", "Deleted Items", "Deleted Messages", "Deleted", "Bin"},
}

// HasUsualName reports whether path is a top-level folder with a name usual for
// role. That makes no folder the account's own for the role; SystemFolder names
// that one.
func HasUsualName(role Role, path string) bool {
	return slices.ContainsFunc(conventionalNames[role], func(name string) bool { return strings.EqualFold(name, path) })
}

// FindSystemFolder is the folder of items that serves role: the one the server
// gives that role; else the one the account's configuration names; else one
// with a conventional name at the top level, or directly in the inbox, where
// some IMAP servers keep every folder. A folder nested anywhere else is the
// user's, whatever it is called.
func FindSystemFolder(role Role, items []Item, configured string) (Folder, error) {
	var marked string
	for _, it := range items {
		if !strings.EqualFold(it.Role, string(role)) {
			continue
		}
		if marked != "" && marked != it.FullName {
			return Folder{}, fmt.Errorf("more than one folder has role %s", role)
		}
		marked = it.FullName
	}
	if marked != "" {
		return FromServer(marked), nil
	}
	names := conventionalNames[role]
	if configured != "" {
		names = append([]string{configured}, names...)
	}
	for _, prefix := range []string{"", "INBOX/", "INBOX."} {
		for _, name := range names {
			path, err := rolePath(items, prefix+name, configured)
			if err != nil {
				return Folder{}, err
			}
			if path != "" {
				return FromServer(path), nil
			}
		}
	}
	paths := make(map[string]bool, len(items))
	for _, it := range items {
		paths[it.FullName] = true
	}
	for _, name := range names {
		if err := NestedOnly(name, paths); err != nil {
			return Folder{}, fmt.Errorf("%w: %w", ErrNoSystemFolder, err)
		}
	}
	return Folder{}, NoSystemFolder(role)
}

// NoSystemFolder is the ErrNoSystemFolder for role.
func NoSystemFolder(role Role) error {
	return fmt.Errorf("%w: the account has no %s folder (the server marks none, and none is called %q)",
		ErrNoSystemFolder, role, conventionalNames[role])
}

// SpamSettingConflict reports that spam_folder names a folder other than the
// account's spam folder. Mail is filed in the account's; emptying is refused,
// since nothing says which of the two was meant.
func SpamSettingConflict(configured string, spam Folder) error {
	return fmt.Errorf("spam_folder is %q, but the account's spam folder is %q; nothing was deleted: to empty %q, set spam_folder to it",
		configured, spam, spam)
}

// Only an explicit configured path disambiguates case-distinct names.
func rolePath(items []Item, name, configured string) (string, error) {
	var match string
	ambiguous := false
	for _, it := range items {
		if !strings.EqualFold(it.FullName, name) {
			continue
		}
		if it.FullName == configured {
			return it.FullName, nil
		}
		ambiguous = ambiguous || (match != "" && match != it.FullName)
		match = it.FullName
	}
	if ambiguous {
		return "", fmt.Errorf("ambiguous system folder %q, configure its exact path", name)
	}
	return match, nil
}
