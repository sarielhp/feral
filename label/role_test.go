package label

import (
	"errors"
	"testing"
)

func TestFindSystemFolder(t *testing.T) {
	folder := func(path, role string) Item { return Item{FullName: path, Role: role} }
	cases := map[string]struct {
		role       Role
		items      []Item
		configured string
		want       string
	}{
		"the server's word beats a name":         {RoleTrash, []Item{folder("Trash", ""), folder("Deleted Items", "trash")}, "", "Deleted Items"},
		"a role is found under any name":         {RoleSpam, []Item{folder("Spam", ""), folder("Nežádoucí", "junk")}, "Spam", "Nežádoucí"},
		"a configured name beats a usual one":    {RoleSpam, []Item{folder("Spam", ""), folder("Rubbish", "")}, "rubbish", "Rubbish"},
		"a usual name in any case":               {RoleTrash, []Item{folder("INBOX", ""), folder("deleted items", "")}, "", "deleted items"},
		"a server that keeps all in the inbox":   {RoleTrash, []Item{folder("INBOX", ""), folder("INBOX.Trash", "")}, "", "INBOX.Trash"},
		"the top level beats the inbox":          {RoleTrash, []Item{folder("INBOX/Trash", ""), folder("Bin", "")}, "", "Bin"},
		"a nested namesake is the user's":        {RoleTrash, []Item{folder("Old/Trash", ""), folder("Projects/Deleted Items", "")}, "", ""},
		"a configured name that is not a folder": {RoleSpam, []Item{folder("Research/Spam", "")}, "Spam", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := FindSystemFolder(tc.role, tc.items, tc.configured)
			if got.String() != tc.want || (tc.want == "") != errors.Is(err, ErrNoSystemFolder) {
				t.Errorf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
