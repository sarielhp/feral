package jmap

import (
	"net/http"
	"strings"
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/label"

	"git.sr.ht/~rockorager/go-jmap"
)

// The server's roles decide, not the names: here the junk mailbox has another
// name, and Spam and Trash are the user's.
func TestSystemFolderFollowsTheServersRoles(t *testing.T) {
	c := mailboxListTestClient(mockTransport(func(req *http.Request) *http.Response {
		t.Errorf("unexpected request to %s", req.URL)
		return &http.Response{StatusCode: http.StatusInternalServerError, Body: http.NoBody, Request: req}
	}))
	c.mailboxID = map[string]jmap.ID{"Inbox": "in", "Spam": "s", "Junk Mail": "j", "Trash": "t", "Bin": "b", "Old/Sent": "os", "Gesendet": "g"}
	c.mailboxRole = map[jmap.ID]string{"in": "inbox", "j": "junk", "b": "trash", "g": "sent"}
	c.account.SpamFolder = "Spam"
	backendtest.SystemFolders(t, c, map[label.Role]string{label.RoleSpam: "Junk Mail", label.RoleTrash: "Bin", label.RoleSent: "Gesendet"})
	if err := c.DeleteAllSpam(); err == nil || !strings.Contains(err.Error(), "Junk Mail") {
		t.Errorf("emptying spam with spam_folder on another mailbox: err = %v; want a refusal naming both", err)
	}
}
