package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// F7's d deletes a saved search with no gate at all. Under --dry-run --
// which promises no writes at all, and which the sibling save of a tagged
// set (saveTaggedAsVirtualFolder) honours by reporting instead -- the
// deletion must report, not remove the saved set file.
func TestVirtualBrowserDeleteDryRunKeepsSavedSearch(t *testing.T) {
	cacheDir := cachedir.At(t.TempDir())
	keep := &virtual.Mailbox{Name: "Keep", Description: "keep me", MessageIDs: []email.ID{"m1"}}
	if err := virtual.Save(cacheDir, keep); err != nil {
		t.Fatal(err)
	}

	// Production --dry-run state: DryRun implies ReadOnly (cliBeforeRun).
	cfg := &cfg_g.Config{
		SelectedAccount: "Personal",
		ReadOnly:        true,
		DryRun:          true,
		Accounts:        []cfg_acc.AccountConfig{{Name: "Personal", Type: "gmail"}},
		Paths:           cfg_g.Paths{CacheRoot: t.TempDir()},
		AccountCache:    cacheDir,
	}
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "INBOX", nil)
	m.cfg = cfg
	m.virtualMailboxes = []virtual.Mailbox{*keep}
	m.virtualCursor = 0

	m.kVirtualBrowser(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})

	if _, err := virtual.Load(cacheDir, "Keep"); err != nil {
		t.Errorf("saved search %q was deleted under --dry-run: %v", "Keep", err)
	}
}
