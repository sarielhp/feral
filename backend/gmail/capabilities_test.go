package gmail

import (
	"slices"
	"testing"

	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// Gmail declares its system labels and every spelling it resolves for
// Sent and Drafts, so no caller lists the server to find them -- and no
// caller branches on the backend's name to know that.
func TestGmailCapabilities(t *testing.T) {
	c := NewClient(AccountConfig{Name: "g", Type: "gmail"}, &Config{}, report.Discard())
	caps := c.Capabilities()
	want := mailclient.WellKnownFolders{Archive: "Archive", Drafts: "DRAFTS", Sent: "SENT", Spam: "SPAM"}
	if caps.WellKnownFolders != want {
		t.Errorf("WellKnownFolders = %+v, want %+v", caps.WellKnownFolders, want)
	}
	if caps.SingleFolder || caps.FoldersHaveRoles || caps.RemoveByDelete || caps.IDsChangeOnMove {
		t.Errorf("Capabilities() = %+v; want only well-known folders and authored names set", caps)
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
