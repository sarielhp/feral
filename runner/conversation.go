package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/mailops"
	"github.com/sarielhp/feral/related"
	"github.com/sarielhp/feral/report"
)

// ConversationService builds conversations for the TUI's V key. It is
// the implementation behind tui.ConversationOps, bound in NewTuiBackend.
type ConversationService struct {
	// Now is the clock the fallback window is measured from; nil is
	// time.Now. Injectable so a test can sit on the 30-day boundary.
	Now func() time.Time
	// Rep reports the client Conversation builds for itself; nil
	// discards.
	Rep report.Reporter
	// Client, when set, is the client asked for server candidates by
	// Conversation. The TUI path passes its own client through
	// ConversationWithClient instead, so this is for direct callers
	// and tests.
	Client mailclient.MailClient
}

func (s ConversationService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Conversation builds the conversation around seed from cfg's account
// cache, unioned with the server's candidates when a client can be
// built for the selected account, and saves it as a virtual mailbox
// under its result name, so building the same conversation again
// replaces its view. Saving a result set is caching -- a fact the server
// reported, re-derivable by deleting the cache -- so it is allowed under
// --read-only and --dry-run alike. ctx is the caller's busy notice's:
// cancelling it abandons the build and saves nothing. A client that
// cannot be built, or whose server questions fail, leaves the cache
// result standing (the failures the server itself reports are named in
// the result's Warning).
func (s ConversationService) Conversation(ctx context.Context, cfg *cfg_g.Config, seed *email.Email) (related.Result, error) {
	return s.ConversationWithClient(ctx, cfg, s.clientFor(cfg), seed)
}

// ConversationWithClient is Conversation over an explicit client: the one
// the TUI is already driving for the account, whose cache is the one the
// conversation is built from. It satisfies the TUI's optional
// client-aware conversation interface, so pressing V asks the server
// through the same decorated client (read-only included) the list is
// showing.
func (s ConversationService) ConversationWithClient(ctx context.Context, cfg *cfg_g.Config, client mailclient.MailClient, seed *email.Email) (related.Result, error) {
	if cfg == nil || cfg.AccountCache.IsZero() {
		return related.Result{}, related.ErrNoCache
	}
	opts := related.Options{
		Now:          s.now(),
		OwnAddresses: cfg.OwnAddresses(),
	}
	if client != nil {
		opts.Finder = client
		opts.Accessor = client
	}
	res, err := related.Conversation(ctx, related.NewCacheReader(cfg.AccountCache), seed, opts)
	if err != nil {
		return related.Result{}, err
	}
	if err := virtual.Save(cfg.AccountCache, res.Mailbox()); err != nil {
		return related.Result{}, fmt.Errorf("save conversation %q: %w", res.Name, err)
	}
	return res, nil
}

// clientFor is the client Conversation asks the server through: the
// service's own when set, else one built for cfg's selected account. A
// build failure is not an error here -- the conversation is built from
// the cache either way, and a client that cannot be built has no server
// thread to add.
func (s ConversationService) clientFor(cfg *cfg_g.Config) mailclient.MailClient {
	if s.Client != nil {
		return s.Client
	}
	if cfg == nil {
		return nil
	}
	client, err := mailops.GetClientForSelected(cfg, report.Or(s.Rep))
	if err != nil {
		return nil
	}
	return client
}
