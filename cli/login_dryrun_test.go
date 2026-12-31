package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
)

// --dry-run account login set the working token aside and signed in anew.
func TestAccountLoginUnderDryRunLeavesTheToken(t *testing.T) {
	session, configPath, _ := setupTestBlockSession(t)
	token := filepath.Join(filepath.Dir(configPath), "token.json")
	if err := os.WriteFile(token, []byte("working"), 0o600); err != nil {
		t.Fatal(err)
	}
	asked := false
	session.Deps.Accounts = stubAccounts{TokenPathFn: func(string, cfg_acc.AccountConfig) (string, error) { return token, nil }}
	session.Deps.Clients = stubClients{ForSelectedFn: func(c *cfg_g.Config) (mailclient.MailClient, error) {
		asked = true
		return &mailclient.MockMailClient{Cfg: c}, os.WriteFile(token, []byte("new"), 0o600)
	}}
	session.Config.DryRun = true
	if err := runAccountLogin(session, []string{"default"}); err == nil {
		t.Error("a login under --dry-run was not refused")
	}
	if data, _ := os.ReadFile(token); string(data) != "working" || asked {
		t.Errorf("token = %q, sign-in started: %v", data, asked)
	}
}
