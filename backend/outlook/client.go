package outlook

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/label"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

const maxErrorBodyBytes = 4096

func readErrorBody(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, maxErrorBodyBytes))
	return string(b)
}

type client struct {
	config  *cfg_g.Config
	account cfg_acc.AccountConfig
	client  *http.Client
	rep     report.Reporter
	// immutableIDs is set by init when the account's cache is keyed by
	// Graph's immutable IDs. See usesImmutableIDs.
	immutableIDs bool
	// idsChangeOnMove is worked out once, at construction, from the
	// cache manifest mailops has already settled; Capabilities returns
	// it without touching the disk again.
	idsChangeOnMove bool

	initMu        sync.Mutex
	folderMu      sync.Mutex
	cachedFolders map[string]string
}

// NewClient builds a client that reports progress through rep. A nil rep
// discards, which suits a caller that has nowhere to show it.
func NewClient(acc cfg_acc.AccountConfig, config *cfg_g.Config, rep report.Reporter) mailclient.MailClient {
	var acct cachedir.Account
	if config != nil {
		acct = config.AccountCache
	}
	return &client{
		config:          config,
		account:         acc,
		rep:             report.Or(rep),
		idsChangeOnMove: !meta.ImmutableIDs(acct),
	}
}

func (c *client) init() error {
	c.initMu.Lock()
	defer c.initMu.Unlock()
	if c.client != nil {
		return nil
	}
	c.immutableIDs = c.usesImmutableIDs()
	c.client = getOutlookClient(c.config, c.account.Name, c.rep, c.immutableIDs)
	return nil
}

func (c *client) invalidateFolderCache() {
	c.folderMu.Lock()
	c.cachedFolders = nil
	c.folderMu.Unlock()
}

// usesImmutableIDs reports whether this account's cache is keyed by Graph's
// immutable IDs, as its manifest says. A cache keyed by the default IDs keeps
// them until `utils cache outlook-ids` migrates it: mixing the two would split
// every message in two. A client built without the factory, which writes the
// manifest, finds none: an empty cache then starts with immutable IDs.
func (c *client) usesImmutableIDs() bool {
	acct := c.config.AccountCache
	if acct.IsZero() {
		return false
	}
	m, ok, err := meta.Read(acct)
	if err != nil {
		return false
	}
	if ok {
		return m.IDScheme == meta.SchemeGraphImmutable
	}
	return !meta.HoldsMessages(acct)
}

func (c *client) Validate() error {
	if err := cfg_g.ValidateAccountParams(c.account); err != nil {
		return err
	}
	if err := c.init(); err != nil {
		return err
	}

	resp, err := c.client.Get("https://graph.microsoft.com/v1.0/me/mailFolders")
	if err != nil {
		return fmt.Errorf("outlook validation request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("outlook API returned status code %d", resp.StatusCode)
	}

	return nil
}

func (c *client) Config() *cfg_g.Config {
	return c.config
}

func (c *client) inboxName() string {
	return "Inbox"
}

func (c *client) RewriteRuleLabelCasing(label string) string {
	if strings.EqualFold(label, "inbox") {
		return "Inbox"
	}
	return label
}

func (c *client) BackendType() string { return "outlook" }

// Capabilities declares Outlook's fixed spam destination -- ReportSpam
// moves to "Junk Email" whatever folder is configured -- and whether this
// account's IDs change on a move. That last fact is the cache's, not the
// backend's: Graph's default IDs change whenever a message moves, its
// immutable ones do not, and the manifest says which scheme the cache is
// keyed by. It is settled once, at construction -- mailops builds the
// client only after meta.Open has run -- and stored, so this method
// never touches the disk. A cache with no manifest recorded yet (a dry
// run in which mailops worked the scheme out in memory and wrote
// nothing) counts as changing: claiming stability the manifest does not
// record could undo by an ID that names nothing.
func (c *client) Capabilities() mailclient.Capabilities {
	return mailclient.Capabilities{
		WellKnownFolders: mailclient.WellKnownFolders{Spam: "Junk Email"},
		IDsChangeOnMove:  c.idsChangeOnMove,
	}
}

// InboxFolder is the account's inbox, as the server names it.
func (c *client) InboxFolder() label.Folder {
	return label.FromServer(c.inboxName())
}
