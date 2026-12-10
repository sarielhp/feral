package outlook

import (
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"
)

// Outlook fixes its spam destination, and whether its IDs change on a move
// is its cache manifest's fact: Graph's immutable IDs survive a move, its
// default IDs do not, and a cache with no manifest recorded (a dry run
// writes none) counts as changing rather than claiming a stability
// nothing has recorded.
func TestOutlookCapabilities(t *testing.T) {
	acct := func(manifest *meta.Manifest) cachedir.Account {
		dir := cachedir.At(t.TempDir())
		if manifest != nil {
			if err := meta.Write(dir, *manifest); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	cases := []struct {
		name     string
		manifest *meta.Manifest
		want     bool
	}{
		{name: "immutable IDs", manifest: &meta.Manifest{Version: meta.CurrentVersion, Backend: "outlook", IDScheme: meta.SchemeGraphImmutable}},
		{name: "default IDs", manifest: &meta.Manifest{Version: meta.CurrentVersion, Backend: "outlook", IDScheme: meta.SchemeGraphDefault}, want: true},
		{name: "no manifest yet", want: true},
	}
	for _, tc := range cases {
		// The manifest is written before the client is constructed, as
		// mailops does: IDsChangeOnMove is settled at construction.
		acctDir := acct(tc.manifest)
		c := NewClient(cfg_acc.AccountConfig{Name: "o", Type: "outlook"},
			&cfg_g.Config{AccountCache: acctDir}, report.Discard())
		caps := c.Capabilities()
		if caps.WellKnownFolders.Spam != "Junk Email" {
			t.Errorf("%s: spam = %q, want Junk Email", tc.name, caps.WellKnownFolders.Spam)
		}
		if caps.IDsChangeOnMove != tc.want {
			t.Errorf("%s: IDsChangeOnMove = %v, want %v", tc.name, caps.IDsChangeOnMove, tc.want)
		}
		if caps.SingleFolder || caps.FoldersHaveRoles || caps.RemoveByDelete || len(caps.AuthoredFolderNames) != 0 {
			t.Errorf("%s: Capabilities() = %+v; want only the spam name and ID stability set", tc.name, caps)
		}
	}
}
