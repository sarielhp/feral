package gmail

import (
	"slices"
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"
)

// Gmail declares its system labels and every spelling it resolves for
// Sent and Drafts, so no caller lists the server to find them -- and no
// caller branches on the backend's name to know that.
func TestGmailCapabilities(t *testing.T) {
	c := NewClient(AccountConfig{Name: "g", Type: "gmail"}, &Config{}, report.Discard())
	caps := c.Capabilities()
	backendtest.SystemFolders(t, c, map[label.Role]string{
		label.RoleArchive: "Archive", label.RoleDrafts: "DRAFT", label.RoleSent: "SENT",
		label.RoleSpam: "SPAM", label.RoleTrash: "TRASH",
	})
	if caps.SingleFolder || caps.FoldersHaveRoles || caps.RemoveByDelete || caps.IDsChangeOnMove {
		t.Errorf("Capabilities() = %+v; want only authored names set", caps)
	}
	for _, name := range []string{"SENT", "sent mail", "DRAFT", "[Gmail]/Sent Mail", "[Google Mail]/Drafts"} {
		if !caps.IsAuthoredFolderName(name) {
			t.Errorf("authored %q not recognised", name)
		}
	}
	if !slices.Contains(caps.AuthoredFolderNames, "[Gmail]/Sent Mail") {
		t.Error("the IMAP spelling [Gmail]/Sent Mail is not declared")
	}
	for _, name := range []string{"[Gmail]/Trash", "[Gmail]/Spam", "Sent Items", "INBOX"} {
		if caps.IsAuthoredFolderName(name) {
			t.Errorf("authored %q recognised; want only Sent/Drafts spellings", name)
		}
	}
	if len(caps.AuthoredFolderNames) != 12 {
		t.Errorf("%d authored names, want 3 prefixes x 4 bases", len(caps.AuthoredFolderNames))
	}
	// The returned slice is a copy: mutating it must not reach the next caller.
	caps.AuthoredFolderNames[0] = "mutated"
	if fresh := c.Capabilities(); slices.Contains(fresh.AuthoredFolderNames, "mutated") || !slices.Contains(fresh.AuthoredFolderNames, "Sent") {
		t.Errorf("Capabilities() shared its authored names: %v", fresh.AuthoredFolderNames)
	}
}
