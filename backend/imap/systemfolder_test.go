package imap

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/label"

	goimap "github.com/emersion/go-imap/v2"
)

// The server marks its system folders, and only when asked to; a Trash of the
// user's beside the marked one is an ordinary folder.
func TestSystemFolderFollowsTheServersMarks(t *testing.T) {
	h := startMemServer(t)
	h.createFolder(t, "Trash")
	h.createFolder(t, "Junk")
	h.createFolder(t, "Old/Drafts")
	h.marked = map[string]goimap.MailboxAttr{"Papierkorb": goimap.MailboxAttrTrash}
	c := h.newTestClient(t)
	backendtest.SystemFolders(t, c, map[label.Role]string{label.RoleTrash: "Papierkorb", label.RoleSpam: "Junk"})
	if got, err := c.SystemFolder(label.RoleDrafts); !errors.Is(err, label.ErrNoSystemFolder) {
		t.Errorf("drafts = %q, %v; want none, Old/Drafts being nested", got, err)
	}
}
