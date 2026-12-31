package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// Naming another calendar account left the flag on the earlier one, and the
// next load, which keeps the first flag, took the choice back.
func TestAccountCalendarMovesToTheAccountNamed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	accounts := []cfg_acc.AccountConfig{
		{Name: "first", Type: "gmail", CalendarManager: true},
		{Name: "second", Type: "gmail"},
	}
	if err := cfg_g.SaveConfigFile(path, &cfg_g.FileConfig{Accounts: &accounts}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	session := &Session{Out: &out, Config: &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: dir, CacheRoot: dir}}}
	for _, args := range [][]string{{"second"}, nil} {
		if err := runAccountCalendar(session, args); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(out.String(), "account: second") {
		t.Errorf("the calendar account is now %q", out.String())
	}
}
