package screener

import (
	"testing"

	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

func folderClient(labels []string, items []label.Item, roles bool) *mailclient.MockMailClient {
	return &mailclient.MockMailClient{
		Labels:          labels,
		LabelItems:      items,
		BackendTypeVal:  "jmap",
		CapabilitiesVal: mailclient.Capabilities{FoldersHaveRoles: roles},
	}
}

// The folder is found by its exact name in any case and created only when
// there is none; Projects/Screener merely ends in the name and is not it.
func TestEnsureFolderCreatesAndReuses(t *testing.T) {
	c := folderClient([]string{"INBOX", "Projects/Screener"}, nil, true)
	got, err := EnsureFolder(c)
	if err != nil || got.String() != FolderName {
		t.Fatalf("EnsureFolder = %q, %v", got, err)
	}
	if len(c.EnsuredLabels) != 1 || c.EnsuredLabels[0] != FolderName {
		t.Errorf("ensured %v; want [%s]", c.EnsuredLabels, FolderName)
	}

	c = folderClient([]string{"INBOX", "screener"}, nil, true)
	got, err = EnsureFolder(c)
	if err != nil || got.String() != "screener" {
		t.Fatalf("EnsureFolder = %q, %v; want the existing folder", got, err)
	}
	if len(c.EnsuredLabels) != 0 {
		t.Errorf("ensured %v; want nothing created", c.EnsuredLabels)
	}
}

// A Screener folder with any JMAP role is the server's own: screened mail
// waits in Screener by feral instead, as snoozed mail does beside a
// server's Snoozed. A plain Screener folder is feral's (or the user's) and
// is used. Only a backend whose folders carry roles is consulted.
func TestFolderAvoidsTheServersOwnScreenerFolder(t *testing.T) {
	cases := []struct {
		name, role, want string
		noRoles          bool
		ownExists        bool
	}{
		{name: "the server's own, any role", role: "junk", want: OwnFolderName},
		{name: "the server's own, another role", role: "snoozed", want: OwnFolderName},
		{name: "the server's own, ours exists", role: "inbox", want: OwnFolderName, ownExists: true},
		{name: "a plain folder", want: FolderName},
		{name: "folders carry no roles", role: "junk", noRoles: true, want: FolderName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			labels := []string{"INBOX", FolderName}
			if tc.ownExists {
				labels = append(labels, OwnFolderName)
			}
			c := folderClient(labels, []label.Item{{Name: FolderName, FullName: FolderName, Role: tc.role}}, !tc.noRoles)

			if got, err := FolderNameFor(c); err != nil || got != tc.want {
				t.Errorf("FolderNameFor = %q, %v; want %q", got, err, tc.want)
			}
			got, err := EnsureFolder(c)
			if err != nil || got.String() != tc.want {
				t.Fatalf("EnsureFolder = %q, %v; want %q", got, err, tc.want)
			}
			wantEnsured := 0
			if tc.want == OwnFolderName && !tc.ownExists {
				wantEnsured = 1
			}
			if len(c.EnsuredLabels) != wantEnsured {
				t.Errorf("ensured %v; want %d creation(s)", c.EnsuredLabels, wantEnsured)
			}
			if wantEnsured == 1 && c.EnsuredLabels[0] != OwnFolderName {
				t.Errorf("ensured %v; want [%s]", c.EnsuredLabels, OwnFolderName)
			}
		})
	}
}
