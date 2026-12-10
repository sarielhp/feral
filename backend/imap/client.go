package imap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// inboxName is the one mailbox every IMAP server has, spelled as the
// RFC requires it. Folder resolution above this backend matches it
// case-insensitively against the listing.
const inboxName = "INBOX"

// defaultFolderLimit bounds a folder sync when the configuration names
// no limit, as Outlook's sync does.
const defaultFolderLimit = 100

// opTimeout bounds one network operation when the caller's context
// carries no deadline of its own. It is a variable so a test can shrink
// a stall instead of waiting it out.
var opTimeout = 60 * time.Second

// dial connects to addr and returns a client that has not logged in yet.
// It is the backend's one connection seam: production is implicit TLS
// (imaps) and never falls back to plaintext, while tests replace it to
// speak plaintext to a local in-memory server. The dial honours ctx's
// deadline through the dialer's timeout; LOGIN is waited on under a
// context watcher in ensureConn.
var dial = func(ctx context.Context, addr string) (*imapclient.Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	timeout := 30 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		if until := time.Until(deadline); until > 0 {
			timeout = until
		}
	}
	options := &imapclient.Options{
		Dialer:    &net.Dialer{Timeout: timeout},
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}
	return imapclient.DialTLS(addr, options)
}

type client struct {
	config  *cfg_g.Config
	account cfg_acc.AccountConfig
	rep     report.Reporter

	// mu serialises every use of conn. An IMAP connection has one
	// selected mailbox, so a SELECT for one folder interleaved with
	// another goroutine's FETCH would fetch from the wrong folder;
	// go-imap permits concurrent commands but cannot order them for us.
	mu   sync.Mutex
	conn *imapclient.Client
}

var _ mailclient.MailClient = (*client)(nil)

// NewClient builds a read-only IMAP client for acc. It dials lazily on
// first use, like the other backends, so building one never touches the
// network.
func NewClient(acc cfg_acc.AccountConfig, config *cfg_g.Config, rep report.Reporter) mailclient.MailClient {
	return &client{config: config, account: acc, rep: report.Or(rep)}
}

func (c *client) cacheDir() cachedir.Account {
	return c.config.CacheDir()
}

// folderLimit is the configured sync bound, with the backends' usual
// fallback when it is unset.
func (c *client) folderLimit() int {
	if c.config == nil || c.config.Limit <= 0 {
		return defaultFolderLimit
	}
	return c.config.Limit
}

func (c *client) serverAddr() (string, error) {
	host := strings.TrimSpace(c.account.IMAPHost)
	if host == "" && c.config != nil {
		host = strings.TrimSpace(c.config.IMAPHost)
	}
	if host == "" {
		return "", fmt.Errorf("imap account %s: imap_host is missing", c.account.Name)
	}
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+len("://"):]
	}
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host, nil
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), "993"), nil
}

func (c *client) username() string {
	if c.account.Username != "" {
		return c.account.Username
	}
	if c.config != nil {
		return c.config.Username
	}
	return ""
}

func (c *client) password() string {
	if c.account.Password != "" {
		return c.account.Password
	}
	if c.config != nil {
		return c.config.Password
	}
	return ""
}

// Validate checks the account's configured fields and proves the server
// answers a LOGIN.
func (c *client) Validate() error {
	if err := cfg_g.ValidateAccountParams(c.account); err != nil {
		return err
	}
	return c.locked(context.Background(), func(context.Context, *imapclient.Client) error { return nil })
}

func (c *client) BackendType() string { return "imap" }

// Capabilities declares the facts a caller may act on. Folders are
// discovered from LIST, so no well-known folder is named a priori and
// spam stays the configured folder; roles are not read, so
// FoldersHaveRoles is false; and a UID names one folder under one
// UIDVALIDITY, so IDsChangeOnMove is true.
func (c *client) Capabilities() mailclient.Capabilities {
	return mailclient.Capabilities{IDsChangeOnMove: true}
}

func (c *client) Config() *cfg_g.Config { return c.config }

// InboxFolder is the account's inbox, as the server names it.
func (c *client) InboxFolder() label.Folder { return label.FromServer(inboxName) }

// locked runs fn on the shared connection under mu, with a deadline:
// ctx's own when it has one, opTimeout otherwise. It is the only way
// the connection is touched, which is what keeps selections and fetches
// paired. fn must fully consume every command it starts, so the
// connection returns to a command boundary; when the deadline passes
// the connection is closed instead, and the next caller redials.
func (c *client) locked(ctx context.Context, fn func(context.Context, *imapclient.Client) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx, cancel := deadlineCtx(ctx)
	defer cancel()

	conn, err := c.ensureConn(opCtx)
	if err != nil {
		return err
	}
	stop := watchContext(opCtx, conn.Close)
	err = fn(opCtx, conn)
	stop()
	if ctxErr := opCtx.Err(); ctxErr != nil {
		c.dropConn()
		if err != nil {
			return fmt.Errorf("%w (operation failed: %w)", ctxErr, err)
		}
		return ctxErr
	}
	if err != nil && !connAlive(conn) {
		c.dropConn()
	}
	return err
}

// deadlineCtx gives ctx a deadline only when it has none, so a caller
// that set one (the read-through store's fetch timeout, a caller's own
// bound) is honoured as written.
func deadlineCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, opTimeout)
}

// watchContext closes conn (through closeConn) when ctx ends, which is
// what unblocks a go-imap Wait or Collect: those commands take no
// context, so closing the connection is the deadline. The returned stop
// ends the watcher at the operation's own end and returns only once it
// has exited: callers cancel ctx right after, and a watcher not yet
// scheduled would then find both channels ready, and select picks at
// random -- closing a healthy connection after a successful command,
// so the next one failed with EOF.
func watchContext(ctx context.Context, closeConn func() error) func() {
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-ctx.Done():
			_ = closeConn()
		case <-done:
		}
	}()
	return func() {
		close(done)
		<-exited
	}
}

// ensureConn returns the live connection, dialling and logging in when
// there is none or the last one died. The caller holds mu.
func (c *client) ensureConn(ctx context.Context) (*imapclient.Client, error) {
	if c.conn != nil && connAlive(c.conn) {
		return c.conn, nil
	}
	c.conn = nil

	addr, err := c.serverAddr()
	if err != nil {
		return nil, err
	}
	conn, err := dial(ctx, addr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("imap dial %s: %w", addr, err)
	}
	stop := watchContext(ctx, conn.Close)
	loginErr := conn.Login(c.username(), c.password()).Wait()
	stop()
	if loginErr != nil {
		_ = conn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("imap login to %s as %s: %w", addr, c.username(), loginErr)
	}
	c.conn = conn
	return conn, nil
}

func (c *client) dropConn() {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}

func connAlive(conn *imapclient.Client) bool {
	select {
	case <-conn.Closed():
		return false
	default:
		return true
	}
}

// selectFolder examines folder read-only and returns what the server
// reported, UIDVALIDITY included. EXAMINE is the read-only SELECT: the
// server refuses flag changes in such a mailbox outright, which is a
// second lock behind BODY.PEEK's.
func selectFolder(conn *imapclient.Client, folder string) (*goimap.SelectData, error) {
	data, err := conn.Select(folder, &goimap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return nil, fmt.Errorf("examine folder %q: %w", folder, err)
	}
	return data, nil
}

// isNonexistentFolder reports whether err is the server's NONEXISTENT
// answer to an EXAMINE: the folder itself is gone, which errNotFound's
// definition names alongside a gone UID and a changed UIDVALIDITY.
func isNonexistentFolder(err error) bool {
	var imapErr *goimap.Error
	return errors.As(err, &imapErr) && imapErr.Code == goimap.ResponseCodeNonExistent
}

// checkValidity enforces the UIDVALIDITY invariant for one fetch: a
// folder recreated since ref was minted answers a different UIDVALIDITY,
// and the UID in ref may now be a different message, so the fetch must
// fail as not-found rather than return it.
func checkValidity(ref messageRef, data *goimap.SelectData) error {
	if data.UIDValidity != ref.uidValidity {
		return fmt.Errorf("%w: folder %q had UIDVALIDITY %d when the message was listed, now %d",
			errNotFound, ref.folder, ref.uidValidity, data.UIDValidity)
	}
	return nil
}
