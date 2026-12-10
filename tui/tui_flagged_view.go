package tui

import (
	"errors"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/related"
	"github.com/sarielhp/feral/terminal"
)

// The Flagged view: the current account's flagged (starred) messages as
// a saved result set, rebuilt from the cache every time it opens. The
// flag itself is the cache index bit `*` set through SetFlagged --
// msg.FlaggedIDs reads that bit alone, so the view needs no server
// round trip, and a message flagged before this session, in any
// folder, is in it. Saving the set is caching, as a conversation's
// is: allowed under --read-only and --dry-run alike.
const (
	// flaggedViewName is the saved set's name, and so the "%virtual:"
	// folder the view opens under.
	flaggedViewName = "Flagged"
	// flaggedTreeFolder is the folder tree's entry for the view: a
	// tree name a person reads, beside All Inboxes. It is not a
	// server folder; enterFolder turns it into the view.
	flaggedTreeFolder = "Flagged"
	// flaggedEmptyText is what the empty view shows.
	flaggedEmptyText = "No flagged messages -- * flags one"
)

// isFlaggedTreeFolder reports whether folder is the tree's Flagged entry.
func isFlaggedTreeFolder(folder string) bool { return folder == flaggedTreeFolder }

// isFlaggedView reports whether folder is the Flagged view's own folder.
func isFlaggedView(folder string) bool { return folder == virtualFolderPrefix+flaggedViewName }

// flaggedAccount is the active account's cache, from the client when
// there is one and from the session config otherwise.
func (m *tuiModel) flaggedAccount() cachedir.Account {
	if cfg := m.Config(); cfg != nil && !cfg.AccountCache.IsZero() {
		return cfg.AccountCache
	}
	if m.cfg != nil {
		return m.cfg.AccountCache
	}
	return cachedir.Account{}
}

// flaggedMailbox builds the Flagged set for account: every ID the
// cache index marks flagged, with the folder the cache indexes it
// under (the first such folder, as related's cache reader chooses).
// An ID no folder index holds keeps no folder, and an action on it
// refuses by name rather than leaving the wrong folder.
func flaggedMailbox(account cachedir.Account) (*virtual.Mailbox, error) {
	ids := msg.FlaggedIDs(account)
	folders, err := flaggedFolderByID(account)
	if err != nil {
		return nil, err
	}
	folderMap := make(map[email.ID]string, len(ids))
	for _, id := range ids {
		if f := folders[id]; f != "" {
			folderMap[id] = f
		}
	}
	return &virtual.Mailbox{
		Name:        flaggedViewName,
		Description: fmt.Sprintf("%d flagged message(s)", len(ids)),
		MessageIDs:  ids,
		FolderMap:   folderMap,
	}, nil
}

// flaggedFolderByID maps each indexed message ID to its folder's
// server name: the folderindex folders resolved through the cached
// folder list when it knows them, else the decoded name. The first
// folder in Folders' order wins for an ID in several folders.
func flaggedFolderByID(account cachedir.Account) (map[email.ID]string, error) {
	byID := make(map[email.ID]string)
	folders, err := folderindex.Folders(account)
	if err != nil {
		return nil, err
	}
	names := related.ServerFolderNames(account)
	for _, decoded := range folders {
		folder := decoded
		if name := folderindex.ServerName(names, decoded); name != "" {
			folder = name
		}
		ids, err := folderindex.IDs(account, folder)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, id := range ids {
			if _, held := byID[id]; !held {
				byID[id] = folder
			}
		}
	}
	return byID, nil
}

// openFlaggedView rebuilds the Flagged set from the cache and opens
// it as the message list, through the saved-set path every other
// result set takes (so its rows name their own folders).
func (m *tuiModel) openFlaggedView() (tea.Model, tea.Cmd) {
	acc := m.flaggedAccount()
	if m.client == nil || acc.IsZero() {
		m.err = fmt.Errorf("no account cache to read flagged messages from")
		m.showError = true
		return m, nil
	}
	box, err := flaggedMailbox(acc)
	if err != nil {
		m.err = fmt.Errorf("cannot build the Flagged view: %w", err)
		m.showError = true
		return m, nil
	}
	if err := virtual.Save(acc, box); err != nil {
		m.err = fmt.Errorf("cannot save the Flagged view: %w", err)
		m.showError = true
		return m, nil
	}
	m.closeTree()
	m.closeHelp()
	m.showError = false
	m.err = nil
	return m.openSavedMailboxAt(box.Name, false)
}

// flaggedFolderItems is the folder tree's Flagged entry, offered when
// the active account has a cache to read it from. Its counts are what
// opening it shows: every flagged ID, unread by the local read marks.
func (m *tuiModel) flaggedFolderItems() []label.Item {
	acc := m.flaggedAccount()
	if acc.IsZero() {
		return nil
	}
	total, unread := flaggedCounts(acc)
	return []label.Item{{
		Name: flaggedTreeFolder, FullName: flaggedTreeFolder,
		IsSystem: true, IsLabel: true,
		MessagesTotal: int64(total), MessagesUnread: int64(unread),
	}}
}

// flaggedCounts counts account's flagged IDs and how many are unread.
func flaggedCounts(account cachedir.Account) (total, unread int) {
	ids := msg.FlaggedIDs(account)
	read := cache.LoadReadState(account)
	for _, id := range ids {
		total++
		if !read[id] {
			unread++
		}
	}
	return total, unread
}

// refreshFlaggedCounts recounts Flagged where the folder trees show
// it: the folder list is fetched once, and a flag set or cleared
// since shows only here, as All Inboxes is recounted on tree open.
func (m *tuiModel) refreshFlaggedCounts() {
	acc := m.flaggedAccount()
	if acc.IsZero() {
		return
	}
	total, unread := flaggedCounts(acc)
	for _, tree := range [][]*label.TreeNode{m.globalTree, m.tree} {
		for _, node := range tree {
			if node.FullName == flaggedTreeFolder {
				node.MessagesTotal, node.MessagesUnread = int64(total), int64(unread)
			}
		}
	}
}

// flaggedEmptyView is the empty Flagged view's body: the one line
// that says what fills it, padded to the rows the index would show.
func flaggedEmptyView(width, rows int) string {
	if rows < 1 {
		rows = 1
	}
	lines := make([]string, rows)
	lines[0] = terminal.Truncate(flaggedEmptyText, width)
	return strings.Join(lines, "\n")
}
