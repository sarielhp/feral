package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/related"
)

// A server failure during the build does not hide the conversation: it
// opens from the cache, and the warning is the status line once the
// async open lands -- not the plain "<name>: N message(s)" count.
func TestConversationServerWarningInStatus(t *testing.T) {
	m, _ := conversationFixture(t, nil)
	const warn = "server thread unavailable: boom; showing the local cache"
	m.bk.Conversation = stubConversation{Fn: func(ctx context.Context, cfg *cfg_g.Config, seed *email.Email) (related.Result, error) {
		res, err := related.Conversation(ctx, related.NewCacheReader(cfg.AccountCache), seed, related.Options{
			Now: convTestNow, OwnAddresses: cfg.OwnAddresses(),
		})
		if err != nil {
			return res, err
		}
		res.Warning = warn
		if err := virtual.Save(cfg.AccountCache, res.Mailbox()); err != nil {
			return res, err
		}
		return res, nil
	}}

	selectConversationRow(m, "b")
	cmd := press(m, "V")
	if cmd == nil {
		t.Fatal("V must start the build")
	}
	drain(t, m, cmd)
	if !isVirtualView(m.currentF) || len(m.emails) != 3 {
		t.Fatalf("folder %q, rows %d; want the cache conversation open", m.currentF, len(m.emails))
	}
	if !strings.Contains(m.saveStatus, "server thread unavailable") {
		t.Errorf("status = %q, want the server warning", m.saveStatus)
	}
}
