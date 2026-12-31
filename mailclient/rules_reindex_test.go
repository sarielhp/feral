package mailclient

import (
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// ruleMover files m1 by a rule and leaves the rest.
type ruleMover struct{ *MockMailClient }

func (ruleMover) CheckAndApplyRules(ids []email.ID, _ label.Folder, _ string) ([]email.ID, error) {
	return slices.DeleteFunc(slices.Clone(ids), func(id email.ID) bool { return id == "m1" }), nil
}

// Messages a rule filed went on being listed in the folder they left.
func TestRulesTakeWhatTheyFiledOffTheFolder(t *testing.T) {
	for target, want := range map[string][]email.ID{"Receipts": {"m2"}, "inbox": {"m1", "m2"}} {
		account := cachedir.At(t.TempDir())
		if err := folderindex.ReplaceAll(account, "INBOX", []email.ID{"m1", "m2"}); err != nil {
			t.Fatal(err)
		}
		cfg := &cfg_g.Config{AccountCache: account}
		cfg.Rules = []cfg_acc.Rule{{Sender: "shop@example.com", Label: target}}
		client := NewCheckingMailClient(ruleMover{&MockMailClient{Cfg: cfg}}, "work", nil)
		if _, err := client.CheckAndApplyRules([]email.ID{"m1", "m2"}, label.FromServer("INBOX"), ""); err != nil {
			t.Fatal(err)
		}
		got, err := folderindex.IDs(account, "INBOX")
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("rule into %s: INBOX lists %v (%v), want %v", target, got, err, want)
		}
	}
}
