package mbox

import (
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
)

// An mbox file declares its shape: one folder, and removal deletes from
// the file rather than moving anything to a trash it does not have.
func TestMboxCapabilities(t *testing.T) {
	c := NewClient(cfg_acc.AccountConfig{Name: "m", Type: "mbox"},
		&cfg_g.Config{AccountCache: cachedir.At(t.TempDir())}, filepath.Join(t.TempDir(), "spool"))
	want := mailclient.Capabilities{SingleFolder: true, RemoveByDelete: true}
	if got := c.Capabilities(); got.SingleFolder != want.SingleFolder || got.RemoveByDelete != want.RemoveByDelete ||
		got.FoldersHaveRoles || got.IDsChangeOnMove || got.WellKnownFolders != (mailclient.WellKnownFolders{}) {
		t.Errorf("Capabilities() = %+v, want %+v", got, want)
	}
}
