package tui

import (
	"context"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/related"
)

// recordedConversationOps records what the conversation build was asked to
// run on: which cfg (hence which account cache) and which client.
type recordedConversationOps struct {
	gotCfg    *cfg_g.Config
	gotClient mailclient.MailClient
}

func (s *recordedConversationOps) Conversation(_ context.Context, cfg *cfg_g.Config, seed *email.Email) (related.Result, error) {
	s.gotCfg = cfg
	return related.Result{Name: "thread: x", IDs: []email.ID{seed.ID}}, nil
}

func (s *recordedConversationOps) ConversationWithClient(_ context.Context, cfg *cfg_g.Config, client mailclient.MailClient, seed *email.Email) (related.Result, error) {
	s.gotCfg = cfg
	s.gotClient = client
	return related.Result{Name: "thread: x", IDs: []email.ID{seed.ID}}, nil
}

// In the unified inbox each row is stamped with its owning account,
// and actions route to that account (planAction/clientForAccountName:
// "never substitutes another account's client"). Pressing V on a Work
// row while Personal is active must build over Work's cache and
// client, not Personal's: otherwise Work's backend ID is asked of
// Personal's server and Work's thread members in Work's cache are
// dropped, while the result is saved into Personal's cache.
func TestConversationUsesSeedAccount(t *testing.T) {
	m, personal, work := unifiedFixture()
	personalAcc := cachedir.At(t.TempDir())
	workAcc := cachedir.At(t.TempDir())
	personal.Cfg.AccountCache = personalAcc
	work.Cfg.AccountCache = workAcc

	rec := &recordedConversationOps{}
	m.bk.Conversation = rec

	// Select the Work row w1.
	for i := range m.emails {
		if m.emails[i].ID == "w1" {
			m.eIdx = i
			m.selectedID = "w1"
		}
	}
	if m.currentEmailID() != "w1" {
		t.Fatalf("current = %q, want w1 (emails=%v)", m.currentEmailID(), m.emails)
	}
	_, cmd := m.openConversation()
	if cmd == nil {
		t.Fatal("V must start a build")
	}
	_ = cmd() // runs the build on the recorded cfg/client

	if rec.gotClient == nil || rec.gotClient.Config() == nil ||
		string(rec.gotClient.Config().SelectedAccount) != "Work" {
		got := "<nil>"
		if rec.gotClient != nil && rec.gotClient.Config() != nil {
			got = string(rec.gotClient.Config().SelectedAccount)
		}
		t.Errorf("build client account = %q, want Work (the seed's account)", got)
	}
	if rec.gotCfg == nil || rec.gotCfg.AccountCache != workAcc {
		got := cachedir.Account{}
		if rec.gotCfg != nil {
			got = rec.gotCfg.AccountCache
		}
		t.Errorf("build cfg cache = %v, want the Work account cache %v", got, workAcc)
	}
}
