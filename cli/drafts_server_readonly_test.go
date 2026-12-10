package cli

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/organize"
)

// simulating() decides whether a drafts trash is only reported, and it
// must not read the session's global flags alone. On a per-account
// read-only account the read-only decorator inside the checking client
// likewise only simulates the move (MoveEmail returns nil having moved
// nothing), so without the client `msg drafts server rm all` would print
// "Trashing all ..." and finish with "Moved N draft(s) ..." for a move
// that never happened. AGENTS.md:
// an account's own read_only counts as --read-only on every path; gate
// with mailclient.Refuses(client), never the session flag alone.
func TestServerDraftsRemoveAllPerAccountReadOnlyReportsWouldMove(t *testing.T) {
	acctCfg := &cfg_g.Config{ReadOnly: true, SelectedAccount: "a", AccountCache: cachedir.At(t.TempDir())}
	mock := &mailclient.MockMailClient{Cfg: acctCfg, Labels: []string{"Drafts", "Trash"}}
	// The production stack for a read-only account: Checking(ReadOnly(backend)).
	client := mailclient.NewCheckingMailClient(mailclient.NewReadOnlyMailClient(mock, "a"), "a", &cache.NoOpCacheStore{})

	s, out := draftsSession(t, stubOrganize{
		ListServerDraftsFn: func(mailclient.MailClient) (string, []organize.ServerDraft, error) {
			return "Drafts", []organize.ServerDraft{{ID: "d1", ShortID: "AAAA0001", Subject: "One"}}, nil
		},
		TrashServerDraftsFn: func(m mailclient.MailClient, folder string, ids []email.ID) (string, error) {
			// What organize.TrashServerDrafts does: move, which the
			// decorator only simulates here.
			if err := m.MoveEmail(ids, label.FromServer(folder), label.FromServer("Trash")); err != nil {
				return "", err
			}
			return "Trash", nil
		},
	})
	// No global --read-only/--dry-run on the session: only the account refuses.
	s.Deps.Clients = stubClients{ForSelectedFn: func(*cfg_g.Config) (mailclient.MailClient, error) { return client, nil }}

	err := runServerDraftsRemove(s, []string{"all"})
	if strings.Contains(out.String(), "Moved 1 draft(s)") {
		t.Errorf("drafts server rm all on a read-only account claimed %q:\n%s", "Moved 1 draft(s)", out)
	}
	if err == nil && !strings.Contains(strings.ToLower(out.String()), "would") {
		t.Errorf("drafts server rm all on a read-only account neither refused nor reported what it would do (err=%v):\n%s", err, out)
	}
}
