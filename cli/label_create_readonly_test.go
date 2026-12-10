package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sarielhp/clihelp"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
)

// Under --read-only the read-only decorator only simulates
// EnsureLabelExists, returning nil having created nothing on the
// server. labelsCreateCmd must therefore ask mailclient.Refuses instead
// of printing "Successfully created label" for a label that does not
// exist — under the global flag and on a per-account read-only account
// alike.
func TestLabelCreateReadOnlyReportsWouldCreate(t *testing.T) {
	acctCfg := &cfg_g.Config{ReadOnly: true, SelectedAccount: "a", AccountCache: cachedir.At(t.TempDir())}
	mock := &mailclient.MockMailClient{Cfg: acctCfg, Labels: []string{"INBOX"}}
	// The production stack for a read-only account: Checking(ReadOnly(backend)).
	client := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(mock, "a"), "a", &cache.NoOpCacheStore{})

	var out, errBuf bytes.Buffer
	// No global --read-only/--dry-run on the session: only the account refuses.
	session := &Session{
		Config: &cfg_g.Config{SelectedAccount: "a"},
		Out:    &out, Err: &errBuf,
		Deps: Deps{Clients: stubClients{ForSelectedFn: func(*cfg_g.Config) (mailclient.MailClient, error) { return client, nil }}},
	}

	err := labelsCreateCmd(session).Run(&clihelp.Context{Args: []string{"NewFolder"}})
	if strings.Contains(errBuf.String(), "Successfully created label") {
		t.Errorf("label create on a read-only account claimed success for a simulated creation (err=%v):\n%s", err, errBuf.String())
	}
	if err == nil && !strings.Contains(strings.ToLower(errBuf.String()+out.String()), "would") {
		t.Errorf("label create on a read-only account neither refused nor reported what it would do (err=%v):\n%s%s", err, out.String(), errBuf.String())
	}
}
