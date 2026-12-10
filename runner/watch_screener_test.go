package runner

import (
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// The watcher's screening of new-sender mail is a MoveEmail from the
// inbox to the Screener folder, created on first use -- never the unspam
// path, which would train the filter on mail nobody has judged.
func TestScreenFromInbox(t *testing.T) {
	client := &mailclient.MockMailClient{
		Cfg:            &cfg_g.Config{},
		InboxFolderVal: "INBOX",
		Labels:         []string{"INBOX"},
	}
	if err := screenFromInbox(client, []email.ID{"m1", "m2"}); err != nil {
		t.Fatalf("screenFromInbox: %v", err)
	}
	if len(client.MovedEmails) != 1 {
		t.Fatalf("moves = %+v, want one", client.MovedEmails)
	}
	move := client.MovedEmails[0]
	if move.SourceLabel != "INBOX" || move.DestLabel != "Screener" || !slices.Equal(move.MessageIDs, []email.ID{"m1", "m2"}) {
		t.Errorf("move = %+v, want m1 and m2 from INBOX to Screener", move)
	}
	if !slices.Equal(client.EnsuredLabels, []string{"Screener"}) {
		t.Errorf("ensured labels %v, want the Screener folder created", client.EnsuredLabels)
	}
	if len(client.MovedToInbox) != 0 {
		t.Errorf("screening used the unspam path: %+v", client.MovedToInbox)
	}
}

// screenFromInbox must not report success for a move the read-only
// decorator only simulated, nor file into an Outlook cache whose IDs a
// move would replace, nor find anywhere to screen in an mbox account;
// the watcher announces the message in each case instead.
func TestScreenFromInboxRefuses(t *testing.T) {
	root := t.TempDir()
	acct := cachedir.ForAccount(root, "work")
	if err := meta.Write(acct, meta.Manifest{Version: meta.CurrentVersion, Backend: "outlook", IDScheme: meta.SchemeGraphDefault}); err != nil {
		t.Fatal(err)
	}
	plain := &mailclient.MockMailClient{Cfg: &cfg_g.Config{}, Labels: []string{"INBOX"}}
	cases := map[string]struct {
		client mailclient.MailClient
		want   string
	}{
		"read-only decorator": {
			mailclient.NewCheckingMailClient(
				mailclient.NewReadOnlyMailClient(plain, "work"), "work", &cache.NoOpCacheStore{}),
			"read-only",
		},
		"outlook default ids": {
			&mailclient.MockMailClient{
				Cfg:            &cfg_g.Config{SelectedAccount: "work", AccountCache: acct},
				Labels:         []string{"INBOX"},
				BackendTypeVal: "outlook",
			},
			"Outlook default IDs",
		},
		"single-folder account": {
			&mailclient.MockMailClient{
				Cfg:             &cfg_g.Config{},
				Labels:          []string{"INBOX"},
				CapabilitiesVal: mailclient.Capabilities{SingleFolder: true},
			},
			"mbox",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := screenFromInbox(tc.client, []email.ID{"msg-1"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("screenFromInbox = %v, want an error naming %q", err, tc.want)
			}
			if len(plain.MovedEmails) != 0 || len(plain.EnsuredLabels) != 0 {
				t.Errorf("a refused screening reached the backend: moves %+v, ensured %v",
					plain.MovedEmails, plain.EnsuredLabels)
			}
		})
	}
}
