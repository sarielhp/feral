package runner

import (
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// archiveFromInbox must not report success for a move the read-only
// decorator only simulated (the factory's imap shape: wrapped, config flags
// clear). The watcher silences a muted thread only once it is archived, so
// nil here would claim an archive that never happened.
func TestArchiveFromInboxOnReadOnlyDecoratorFails(t *testing.T) {
	root := t.TempDir()
	account := cachedir.ForAccount(root, "work")
	clientCfg := &cfg_g.Config{SelectedAccount: "work", AccountCache: account}
	clientCfg.CacheRoot = root
	clientCfg.ConfigDir = root
	mock := &mailclient.MockMailClient{Cfg: clientCfg, Labels: []string{"INBOX", "Archive"}}
	client := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(mock, "work"), "work", &cache.NoOpCacheStore{})

	err := archiveFromInbox(client, []email.ID{"msg-1"})
	if err == nil {
		t.Error("archiveFromInbox reported success for a simulated move; want an error so the watcher announces the message")
	}
	if len(mock.MovedEmails) != 0 {
		t.Errorf("the simulating client reached the backend: %+v", mock.MovedEmails)
	}
}
