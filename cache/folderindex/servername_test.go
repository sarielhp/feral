package folderindex

import (
	"testing"

	"github.com/sarielhp/feral/cfg_g"
)

// TestServerName: a move names its source as the server spells it, so a
// folder-index key -- lowercased, with every character outside [a-z0-9_-]
// escaped -- is turned back into the folder it was made from.
func TestServerName(t *testing.T) {
	folders := []string{"INBOX", "[Gmail]/All Mail", "Lists/Vendor Mail", "Work"}
	cases := []struct {
		key, want string
	}{
		{cfg_g.SanitizeLabelForCache("Lists/Vendor Mail"), "Lists/Vendor Mail"},
		{cfg_g.SanitizeLabelForCache("[Gmail]/All Mail"), "[Gmail]/All Mail"},
		{"inbox", "INBOX"},
		{"work", "Work"},
		{"WORK", "Work"},
		{"lists/vendor mail", "Lists/Vendor Mail"},
		{"missing", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := ServerName(folders, c.key); got != c.want {
			t.Errorf("ServerName(%q) = %q, want %q", c.key, got, c.want)
		}
	}
}
