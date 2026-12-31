package scan

import (
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// scan -m refused a folder called SPAM only, so on an account whose spam folder
// is Junk Email it reported that folder's mail as spam from itself.
func TestMoveSpamRefusesTheSpamFolderUnderAnyName(t *testing.T) {
	client := &mailclient.MockMailClient{
		Cfg: &cfg_g.Config{}, Labels: []string{"Inbox", "Junk Email"},
		SystemFolderVals: map[label.Role]string{label.RoleSpam: "Junk Email"},
	}
	if _, err := resolveTargetLabels(client, "junk email", true); err == nil {
		t.Error("scan -m accepted the spam folder")
	}
	if _, err := resolveTargetLabels(client, "inbox", true); err != nil {
		t.Errorf("scan -m of the inbox: %v", err)
	}
}
