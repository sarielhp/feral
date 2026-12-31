package cli

import (
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// spam sweep and spam learn read the session's spam_learn, so an account's own
// had no effect; and Gmail's default, the spam folder itself, is refused as a
// place to move spam to.
func TestSpamLearnFolderIsTheAccounts(t *testing.T) {
	for setting, want := range map[string]string{"Taught": "Taught", "": "LearnSpam", "[Gmail]/Spam": "LearnSpam", "SPAM": "LearnSpam"} {
		client := &mailclient.MockMailClient{
			Cfg:              &cfg_g.Config{Policy: cfg_g.Policy{SpamLearn: setting, SpamFolder: "[Gmail]/Spam"}},
			SystemFolderVals: map[label.Role]string{label.RoleSpam: "SPAM"},
		}
		if got := spamLearnFolder(client); got != want {
			t.Errorf("spam_learn %q: %q, want %q", setting, got, want)
		}
	}
}
