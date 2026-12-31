package imap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/label"
)

// folderInfo is one mailbox as LIST reported it.
type folderInfo struct {
	name  string
	delim rune
	attrs []goimap.MailboxAttr
}

// selectable reports whether the mailbox can be EXAMINEyd: a \Noselect
// entry is a container in the hierarchy, not a folder holding mail.
func (f folderInfo) selectable() bool {
	return !slices.Contains(f.attrs, goimap.MailboxAttrNoSelect)
}

// nonexistent reports whether the server says the mailbox does not
// exist; LIST normally omits those, and a listing that includes one
// should not offer it as a folder to open.
func (f folderInfo) nonexistent() bool {
	return slices.Contains(f.attrs, goimap.MailboxAttrNonExistent)
}

// leafName is the folder's own name under its parent: the part after
// the hierarchy delimiter the server reported, which need not be '/'.
func (f folderInfo) leafName() string {
	if f.delim == 0 {
		return f.name
	}
	sep := string(f.delim)
	if i := strings.LastIndex(f.name, sep); i >= 0 {
		return f.name[i+len(sep):]
	}
	return f.name
}

// listFolders asks the server for its mailboxes, the plain LIST "*"
// every IMAP4rev1 server answers. Counts are left unset rather than
// asked for with LIST-STATUS, which a rev1 server may refuse; a folder
// sync fills the index the listing screens read. A server that can mark its
// system folders need not do so unasked (RFC 6154), so it is asked; the
// capabilities are read as announced, since IMAP4rev2 implies the marks but not
// the option.
func listFolders(conn *imapclient.Client) ([]folderInfo, error) {
	var options *goimap.ListOptions
	caps := conn.Caps()
	_, marks := caps[goimap.CapSpecialUse]
	_, extended := caps[goimap.CapListExtended]
	if marks && extended {
		options = &goimap.ListOptions{ReturnSpecialUse: true}
	}
	listed, err := conn.List("", "*", options).Collect()
	if err != nil {
		return nil, err
	}
	folders := make([]folderInfo, 0, len(listed))
	for _, mbox := range listed {
		folders = append(folders, folderInfo{name: mbox.Mailbox, delim: mbox.Delim, attrs: mbox.Attrs})
	}
	return folders, nil
}

// listedFolders is listFolders on the shared connection.
func (c *client) listedFolders(ctx context.Context) ([]folderInfo, error) {
	var folders []folderInfo
	err := c.locked(ctx, func(_ context.Context, conn *imapclient.Client) error {
		var err error
		folders, err = listFolders(conn)
		return err
	})
	return folders, err
}

// collectEntries runs fetch in each selectable folder of folders and
// gathers the entries, skipping a folder that fails with a warning
// under op: one bad folder should not hide the rest of an
// account-wide answer (latest mail, search). When every folder it
// tried failed, it returns an error instead: a total failure must not
// read as an empty account or a search with no matches.
func collectEntries(folders []folderInfo, op string, fetch func(folder string) ([]latestEntry, error)) ([]latestEntry, error) {
	var entries []latestEntry
	var failures []error
	attempted := 0
	for _, folder := range folders {
		if !folder.selectable() || folder.nonexistent() {
			continue
		}
		attempted++
		found, err := fetch(folder.name)
		if err != nil {
			slog.Warn(op+": skipping folder", slog.String("folder", folder.name), slog.Any("error", err))
			failures = append(failures, fmt.Errorf("folder %q: %w", folder.name, err))
			continue
		}
		entries = append(entries, found...)
	}
	if attempted > 0 && len(failures) == attempted {
		return nil, fmt.Errorf("%s: every folder failed: %w", op, errors.Join(failures...))
	}
	return entries, nil
}

func (c *client) GetLabelItems() ([]cfg_acc.Item, error) {
	folders, err := c.listedFolders(context.Background())
	if err != nil {
		return nil, err
	}
	items := make([]cfg_acc.Item, 0, len(folders))
	for _, folder := range folders {
		if folder.nonexistent() {
			continue
		}
		items = append(items, cfg_acc.Item{
			Name:     folder.leafName(),
			FullName: folder.name,
			IsLabel:  folder.selectable(),
		})
	}
	return items, nil
}

// GetMatchingLabels lists the server's mailbox names starting with
// prefix, case-insensitively, sorted: resolution above this backend
// matches typed folder references against these names.
func (c *client) GetMatchingLabels(prefix string) ([]string, error) {
	folders, err := c.listedFolders(context.Background())
	if err != nil {
		return nil, err
	}
	lower := strings.ToLower(prefix)
	var names []string
	for _, folder := range folders {
		if folder.nonexistent() {
			continue
		}
		if strings.HasPrefix(strings.ToLower(folder.name), lower) {
			names = append(names, folder.name)
		}
	}
	sort.Strings(names)
	return names, nil
}

// specialUse are the attributes by which a server marks its system folders
// (RFC 6154).
var specialUse = map[goimap.MailboxAttr]label.Role{
	goimap.MailboxAttrArchive: label.RoleArchive,
	goimap.MailboxAttrDrafts:  label.RoleDrafts,
	goimap.MailboxAttrJunk:    label.RoleSpam,
	goimap.MailboxAttrSent:    label.RoleSent,
	goimap.MailboxAttrTrash:   label.RoleTrash,
}

// SystemFolder is the folder the server marks for role, else the one with a
// conventional name.
func (c *client) SystemFolder(role label.Role) (label.Folder, error) {
	if role == label.RoleInbox {
		return c.InboxFolder(), nil
	}
	folders, err := c.listedFolders(context.Background())
	if err != nil {
		return label.Folder{}, err
	}
	var items []label.Item
	for _, folder := range folders {
		if !folder.selectable() || folder.nonexistent() {
			continue
		}
		item := label.Item{Name: folder.leafName(), FullName: folder.name}
		for _, attr := range folder.attrs {
			if use, ok := specialUse[attr]; ok {
				item.Role = string(use)
			}
		}
		items = append(items, item)
	}
	configured := ""
	if role == label.RoleSpam {
		configured = c.account.SpamFolder
	}
	return label.FindSystemFolder(role, items, configured)
}
