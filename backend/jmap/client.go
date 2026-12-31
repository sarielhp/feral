package jmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sarielhp/feral/backend/spamlearn"
	"github.com/sarielhp/feral/cache/cachedir"
	mailemail "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
	jmapMail "git.sr.ht/~rockorager/go-jmap/mail"
	"git.sr.ht/~rockorager/go-jmap/mail/email"
	"git.sr.ht/~rockorager/go-jmap/mail/mailbox"
)

type client struct {
	spamlearn.Snapshot
	config             *cfg_g.Config
	account            cfg_acc.AccountConfig
	initMu             sync.Mutex
	client             *jmap.Client
	needMailboxesRetry bool
	accID              jmap.ID
	mailboxID          map[string]jmap.ID
	mailboxRole        map[jmap.ID]string
	spamWarning        sync.Once
	confirmedSpam      jmap.ID
	rep                report.Reporter
}

// NewClient builds a client that reports progress through rep. A nil rep
// discards, which suits a caller that has nowhere to show it.
func NewClient(acc cfg_acc.AccountConfig, config *cfg_g.Config, rep report.Reporter) mailclient.MailClient {
	return &client{
		config:  config,
		account: acc,
		rep:     report.Or(rep),
	}
}

func (c *client) init() error {
	return c.initContext(context.Background())
}

func (c *client) initContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.initMu.Lock()
	defer c.initMu.Unlock()
	if c.client != nil && !c.needMailboxesRetry {
		return nil
	}

	if c.client == nil {
		sessionURL := c.account.SessionURL
		if sessionURL == "" {
			sessionURL = c.account.IMAPHost
		}
		if sessionURL == "" {
			return fmt.Errorf("no JMAP session URL is configured for account %s", c.account.Name)
		}

		client := &jmap.Client{
			SessionEndpoint: sessionURL,
		}
		client.WithAccessToken(c.account.Password)
		if client.HttpClient == nil {
			client.HttpClient = &http.Client{}
		}
		client.HttpClient.Timeout = 60 * time.Second
		client.HttpClient.Transport = problemTransport{next: client.HttpClient.Transport}
		if err := authenticateContext(ctx, client); err != nil {
			return fmt.Errorf("JMAP authentication failed for %s: %w", c.account.Username, err)
		}

		c.client = client
		c.accID = client.Session.PrimaryAccounts[jmapMail.URI]
		c.needMailboxesRetry = true
	}

	if err := c.loadMailboxesContext(ctx); err != nil {
		// Keep the mailbox map a previous load built: it is stale, not
		// empty, and the retry flag sends the next init back for a fresh
		// one. Nil-ing it here made a failed reload read as "no mailboxes".
		c.needMailboxesRetry = true
		return err
	}
	c.needMailboxesRetry = false

	return nil
}

func authenticateContext(ctx context.Context, client *jmap.Client) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	client.Lock()
	endpoint := client.SessionEndpoint
	client.Unlock()
	if endpoint == "" {
		return fmt.Errorf("no session url is set")
	}

	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return err
	}

	resp, err := client.HttpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("couldn't authenticate (status %d)", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	s := &jmap.Session{}
	if err := json.Unmarshal(data, s); err != nil {
		return err
	}

	client.Lock()
	client.Session = s
	client.Unlock()

	return nil
}

func (c *client) loadMailboxes() error {
	c.initMu.Lock()
	defer c.initMu.Unlock()
	return c.loadMailboxesContext(context.Background())
}

func (c *client) loadMailboxesContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	req := &jmap.Request{Context: ctx}
	req.Invoke(&mailbox.Get{
		Account: c.accID,
	})
	resp, err := executeJMAPOpWithRetry(ctx, "load mailboxes", func() (*jmap.Response, error) {
		return c.client.Do(req)
	})
	if err != nil {
		c.needMailboxesRetry = true
		return fmt.Errorf("failed to retrieve mailboxes: %w", err)
	}
	// A method-level error (or no Mailbox/get answer) names no mailbox at
	// all: keep the map a previous load built and report the failure,
	// instead of replacing it with an empty one and succeeding.
	if err := methodOutcomeError(resp, "Mailbox/get", (*mailbox.GetResponse)(nil)); err != nil {
		c.needMailboxesRetry = true
		return fmt.Errorf("failed to retrieve mailboxes: %w", err)
	}

	var mbs []*mailbox.Mailbox
	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*mailbox.GetResponse); ok {
			mbs = r.List
		}
	}

	// Filled before they are the client's, so no reader meets half a listing.
	ids, roles := make(map[string]jmap.ID, len(mbs)), make(map[jmap.ID]string, len(mbs))
	getFullPath := mailboxFullPath(mbs)

	for _, mb := range mbs {
		path := getFullPath(mb)
		if _, duplicate := ids[path]; duplicate || path == "" || mb.ID == "" {
			c.needMailboxesRetry = true
			return fmt.Errorf("invalid or ambiguous JMAP mailbox %q", path)
		}
		ids[path] = mb.ID
		roles[mb.ID] = string(mb.Role)
	}
	c.mailboxID, c.mailboxRole = ids, roles
	c.needMailboxesRetry = false

	return nil
}

// errMailboxNotFound is a mailbox the server's list does not hold, as
// opposed to a list that could not be read. Callers that create what is
// missing (getOrCreateMailbox) act only on this one; a failed reload must
// never send them down the create path, where a folder the server already
// holds would be created a second time.
var errMailboxNotFound = errors.New("JMAP mailbox not found")

func (c *client) getMailboxID(name string) (jmap.ID, error) {
	if err := c.init(); err != nil {
		return "", err
	}

	if id, err := c.findMailboxID(name); err == nil {
		return id, nil
	}

	if err := c.loadMailboxes(); err != nil {
		return "", fmt.Errorf("failed to reload mailboxes: %w", err)
	}
	return c.findMailboxID(name)
}

// findMailboxID is the mailbox whose full path is name, in any case. A name
// that only a nested mailbox ends in is refused (label.NestedOnlyError), as is
// one that several mailboxes share but for case: the caller may be about to
// empty the mailbox, and a guess would empty the wrong one. errMailboxNotFound
// is the one answer that lets a caller create it.
func (c *client) findMailboxID(name string) (jmap.ID, error) {
	boxes := c.mailboxes()
	if id, ok := boxes.ids[name]; ok {
		return id, nil
	}
	var matches []string
	for k := range boxes.ids {
		if strings.EqualFold(k, name) {
			matches = append(matches, k)
		}
	}
	if len(matches) > 1 {
		sort.Strings(matches)
		return "", fmt.Errorf("%q could be any of %q; write the one you mean exactly", name, matches)
	}
	if len(matches) == 1 {
		return boxes.ids[matches[0]], nil
	}
	if strings.EqualFold(name, c.inboxName()) {
		for id, role := range boxes.roles {
			if role == string(label.RoleInbox) {
				return id, nil
			}
		}
	}
	if err := label.NestedOnly(name, boxes.ids); err != nil {
		return "", err
	}
	if label.HasUsualName(label.RoleSpam, name) {
		folder, err := label.FindSystemFolder(label.RoleSpam, boxes.items(), "")
		if err == nil {
			return boxes.ids[folder.String()], nil
		}
		if !errors.Is(err, label.ErrNoSystemFolder) {
			return "", err
		}
	}
	return "", fmt.Errorf("%w: %s", errMailboxNotFound, name)
}

// Published maps are immutable. A reader always takes the pair together.
type mailboxSnapshot struct {
	ids   map[string]jmap.ID
	roles map[jmap.ID]string
}

func (c *client) mailboxes() mailboxSnapshot {
	c.initMu.Lock()
	defer c.initMu.Unlock()
	return mailboxSnapshot{c.mailboxID, c.mailboxRole}
}

// getOrCreateMailbox is the mailbox mail is about to be filed in, created if
// there is none of that name.
func (c *client) getOrCreateMailbox(name string) (jmap.ID, error) {
	id, err := c.getMailboxID(name)
	// Only a mailbox the server's list does not hold may be created. A
	// failure to read the list says nothing about whether it is there.
	if !errors.Is(err, errMailboxNotFound) {
		return id, err
	}
	return c.createMailboxPath(name)
}

// createMailboxPath is the mailbox at exactly the path name, creating each
// level that is missing, whatever other mailboxes end in the same name.
func (c *client) createMailboxPath(name string) (jmap.ID, error) {
	parts := strings.Split(name, "/")
	var parentID jmap.ID
	for i, part := range parts {
		currentPath := strings.Join(parts[:i+1], "/")
		id, err := c.getMailboxID(currentPath)
		if err != nil {
			if !mayCreate(err) {
				return "", err
			}
			if id, err = c.createMailboxLevel(context.Background(), currentPath, part, parentID); err != nil {
				return "", err
			}
			if err := c.loadMailboxes(); err != nil {
				return "", err
			}
		}
		parentID = id
	}
	return parentID, nil
}

// mayCreate reports whether a lookup's failure means that no mailbox has that
// full path.
func mayCreate(err error) bool {
	var nested *label.NestedOnlyError
	return errors.Is(err, errMailboxNotFound) || errors.As(err, &nested)
}

func (c *client) EnsureLabelExists(folder label.Folder) error {
	_, err := c.createMailboxPath(folder.String())
	return err
}

func (c *client) MarkAsRead(messageIDs []mailemail.ID) error {
	return c.setSeen(messageIDs, true)
}

func (c *client) MarkAsUnread(messageIDs []mailemail.ID) error {
	return c.setSeen(messageIDs, false)
}

func (c *client) SetFlagged(messageIDs []mailemail.ID, flagged bool) error {
	what := "unflagged"
	if flagged {
		what = "flagged"
	}
	return c.setKeyword(messageIDs, "$flagged", flagged, what)
}

// setSeen sets or clears the $seen keyword, which is JMAP's read flag.
func (c *client) setSeen(messageIDs []mailemail.ID, seen bool) error {
	state := "unread"
	if seen {
		state = "read"
	}
	return c.setKeyword(messageIDs, "$seen", seen, "marked "+state)
}

// setKeyword sets or clears one JMAP keyword on every message, in one
// Email/set. The server's notUpdated map names the messages it
// refused, and those come back as a PartialMoveError -- what did
// happen is reconciled by the caller, never silently counted with
// what did not. what is the verb the refused messages did not get.
func (c *client) setKeyword(messageIDs []mailemail.ID, keyword string, value bool, what string) error {
	if len(messageIDs) == 0 {
		return nil
	}
	if err := c.init(); err != nil {
		return err
	}
	updates := make(map[jmap.ID]jmap.Patch)
	for _, id := range messageIDs {
		updates[jmap.ID(id)] = jmap.Patch{"keywords/" + keyword: value}
	}
	req := &jmap.Request{}
	req.Invoke(&email.Set{
		Account: c.accID,
		Update:  updates,
	})
	resp, err := executeJMAPOpWithRetry(context.Background(), "set keyword "+keyword, func() (*jmap.Response, error) {
		return c.client.Do(req)
	})
	if err != nil {
		return err
	}
	if setErr := checkedEmailSet(resp, toJmapIDs(messageIDs), nil); setErr != nil {
		return setErr
	}
	var failed []mailemail.ID
	var firstErr error
	forEachNotUpdated(resp, func(failedID jmap.ID, errSet *jmap.SetError) {
		failed = append(failed, mailemail.ID(failedID))
		if firstErr == nil {
			firstErr = fmt.Errorf("failed to set %s on %s: %s", keyword, failedID, safeStr(errSet.Description))
		}
	})
	if len(failed) > 0 {
		return &mailclient.PartialMoveError{Failed: failed, Err: firstErr, What: what}
	}
	return nil
}

const maxJMAPAttempts = 4

var jmapRetryBaseDelay = 500 * time.Millisecond

func isRetryableJMAPError(err error) bool {
	if err == nil {
		return false
	}
	var reqErr *jmap.RequestError
	if errors.As(err, &reqErr) {
		switch reqErr.Status {
		case http.StatusTooManyRequests,
			http.StatusServiceUnavailable,
			http.StatusBadGateway,
			http.StatusGatewayTimeout:
			return true
		default:
			return false
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	msg := err.Error()
	if strings.Contains(msg, "HTTP 429") || strings.Contains(msg, "HTTP 503") ||
		strings.Contains(msg, "HTTP 502") || strings.Contains(msg, "HTTP 504") {
		return true
	}
	return false
}

func computeJMAPRetryDelay(attempt int) time.Duration {
	wait := jmapRetryBaseDelay * (1 << attempt)
	half := int64(wait) / 2
	if half <= 0 {
		return wait
	}
	return time.Duration(half) + time.Duration(rand.Int64N(half))
}

func executeJMAPOpWithRetry(ctx context.Context, opName string, do func() (*jmap.Response, error)) (*jmap.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var lastErr error
	for attempt := 0; attempt < maxJMAPAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resp, err := do()
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !isRetryableJMAPError(err) || attempt == maxJMAPAttempts-1 {
			return nil, err
		}
		sleepDur := computeJMAPRetryDelay(attempt)
		slog.Debug("JMAP API throttled, retrying",
			slog.String("op", opName),
			slog.Int("attempt", attempt+1),
			slog.Duration("wait", sleepDur),
			slog.Any("error", err))
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(sleepDur):
		}
	}
	return nil, lastErr
}

const maxMessageDownloadBytes = 50 * 1024 * 1024 // 50MB ceiling

const maxBlobDownloadAttempts = 4

var blobRetryBaseDelay = 500 * time.Millisecond

func blobRetryDelay(resp *http.Response, attempt int) time.Duration {
	if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	wait := blobRetryBaseDelay * (1 << attempt)
	half := int64(wait) / 2
	if half <= 0 {
		return wait
	}
	return time.Duration(half) + time.Duration(rand.Int64N(half))
}

func readBlobResponseBody(resp *http.Response) ([]byte, error) {
	lr := io.LimitReader(resp.Body, maxMessageDownloadBytes+1)
	data, err := io.ReadAll(lr)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxMessageDownloadBytes {
		return nil, fmt.Errorf("download exceeded maximum allowed size (%d bytes)", maxMessageDownloadBytes)
	}
	return data, nil
}

func (c *client) downloadBlob(accountID, blobID, name, contentType string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return c.downloadBlobContext(ctx, accountID, blobID, name, contentType)
}

func (c *client) downloadBlobContext(ctx context.Context, accountID, blobID, name, contentType string) ([]byte, error) {
	urlStr := c.client.Session.DownloadURL
	urlStr = strings.ReplaceAll(urlStr, "{accountId}", url.PathEscape(accountID))
	urlStr = strings.ReplaceAll(urlStr, "{blobId}", url.PathEscape(blobID))
	urlStr = strings.ReplaceAll(urlStr, "{name}", url.PathEscape(name))
	urlStr = strings.ReplaceAll(urlStr, "{type}", url.QueryEscape(contentType))

	var lastStatus int
	var lastBody string
	for attempt := 0; attempt < maxBlobDownloadAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "GET", urlStr, nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.client.HttpClient.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK {
			defer resp.Body.Close()
			return readBlobResponseBody(resp)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		lastStatus = resp.StatusCode
		lastBody = string(body)
		_ = resp.Body.Close()

		if (resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable) || attempt == maxBlobDownloadAttempts-1 {
			break
		}
		wait := blobRetryDelay(resp, attempt)
		slog.Debug("throttled downloading JMAP blob, retrying",
			slog.Int("status", resp.StatusCode),
			slog.Duration("wait", wait),
			slog.Int("attempt", attempt+1))
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}

	return nil, fmt.Errorf("server returned status %d: %s", lastStatus, lastBody)
}

func (c *client) Validate() error {
	if err := cfg_g.ValidateAccountParams(c.account); err != nil {
		return err
	}
	return c.init()
}

func (c *client) GetMatchingLabels(prefix string) ([]string, error) {
	if err := c.init(); err != nil {
		return nil, err
	}

	var result []string
	prefixLower := strings.ToLower(prefix)
	for name := range c.mailboxes().ids {
		if strings.HasPrefix(strings.ToLower(name), prefixLower) {
			result = append(result, name)
		}
	}

	sort.Strings(result)
	return result, nil
}

func syncJMAPReadState(cacheDir cachedir.Account, list []*email.Email) error {
	err := cache.UpdateReadState(cacheDir, func(state map[mailemail.ID]bool) {
		for _, em := range list {
			state[mailemail.ID(em.ID)] = em.Keywords["$seen"]
		}
	})
	if err != nil {
		slog.Error("Failed to save read state after JMAP sync", slog.Any("error", err))
		return fmt.Errorf("failed to save read state: %w", err)
	}
	return nil
}

// syncJMAPFlaggedState records the $flagged keyword the server reported
// for list into the cache index, beside the read state above.
func syncJMAPFlaggedState(cacheDir cachedir.Account, list []*email.Email) error {
	flagged := make(map[mailemail.ID]bool, len(list))
	for _, em := range list {
		flagged[mailemail.ID(em.ID)] = em.Keywords["$flagged"]
	}
	if err := msg.SetFlaggedBatch(cacheDir, flagged); err != nil {
		slog.Error("Failed to save flagged state after JMAP sync", slog.Any("error", err))
		return fmt.Errorf("failed to save flagged state: %w", err)
	}
	return nil
}

func (c *client) queryFolderEmailIDs(mbID jmap.ID, limit int) ([]jmap.ID, error) {
	q := &email.Query{
		Account: c.accID,
		Filter: &email.FilterCondition{
			InMailbox: mbID,
		},
		Sort: []*email.SortComparator{
			{Property: "receivedAt", IsAscending: false},
		},
	}
	if limit < 0 {
		return c.allFolderIDs(q)
	}
	if limit > 0 {
		q.Limit = uint64(limit)
	}
	req := &jmap.Request{}
	req.Invoke(q)

	resp, err := executeJMAPOpWithRetry(context.Background(), "query folder email IDs", func() (*jmap.Response, error) {
		return c.client.Do(req)
	})
	if err != nil {
		return nil, err
	}

	return queryResponseIDs(resp)
}

func (c *client) fetchEmailDetails(ids []jmap.ID, properties []string) ([]*email.Email, error) {
	return c.fetchEmailDetailsContext(context.Background(), ids, properties)
}

func (c *client) fetchEmailDetailsContext(ctx context.Context, ids []jmap.ID, properties []string) ([]*email.Email, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	out := make([]*email.Email, 0, len(ids))
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		reqGet := &jmap.Request{Context: ctx}
		reqGet.Invoke(&email.Get{
			Account:    c.accID,
			IDs:        chunk,
			Properties: properties,
		})

		respGet, err := executeJMAPOpWithRetry(ctx, "fetch email details", func() (*jmap.Response, error) {
			return c.client.Do(reqGet)
		})
		if err != nil {
			return nil, err
		}

		matched := false
		for _, inv := range respGet.Responses {
			switch r := inv.Args.(type) {
			case *email.GetResponse:
				out = append(out, r.List...)
				matched = true
			case *jmap.MethodError:
				return nil, fmt.Errorf("email/get: %s", r.Error())
			}
		}
		if !matched {
			return nil, fmt.Errorf("failed to retrieve email details")
		}
	}
	return out, nil
}

func ensureMessagesDir(cacheDir string) error {
	if err := os.MkdirAll(filepath.Join(cacheDir, "messages"), 0700); err != nil {
		return fmt.Errorf("failed to create messages cache directory: %w", err)
	}
	return nil
}

// FetchAndDownloadEmails downloads emails from a JMAP mailbox.
func (c *client) FetchAndDownloadEmails(folder label.Folder, _ string) ([]mailemail.ID, error) {
	return c.fetchFolder(folder, max(c.config.Limit, 0))
}

func (c *client) fetchFolder(folder label.Folder, limit int) ([]mailemail.ID, error) {
	folderName := folder.String()
	if err := c.init(); err != nil {
		return nil, err
	}

	mbID, err := c.getMailboxID(folderName)
	if err != nil {
		return nil, err
	}

	folderName = ""
	for name, id := range c.mailboxes().ids {
		if id == mbID {
			folderName = name
			break
		}
	}
	if folderName == "" {
		return nil, fmt.Errorf("mailbox changed while resolving %q", folder)
	}
	slog.Info("FetchAndDownloadEmails: querying mailbox", slog.String("folder", folderName), slog.String("mailboxId", string(mbID)))

	ids, err := c.queryFolderEmailIDs(mbID, limit)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		slog.Info("FetchAndDownloadEmails: JMAP query returned no results", slog.String("folder", folderName), slog.String("mailboxId", string(mbID)))
		if replaceErr := folderindex.ReplaceAll(c.config.AccountCache, folderName, []mailemail.ID{}); replaceErr != nil {
			return nil, replaceErr
		}
		return nil, nil
	}

	emailList, err := c.fetchEmailDetails(ids, []string{"id", "blobId", "keywords"})
	if err != nil {
		return nil, err
	}

	cacheDir := c.config.AccountCache
	if err := syncJMAPReadState(cacheDir, emailList); err != nil {
		return nil, err
	}

	if err := ensureMessagesDir(cacheDir.Path()); err != nil {
		return nil, err
	}
	slog.Info("Refreshing JMAP email cache", slog.Int("count", len(emailList)), slog.String("folder", folderName))

	idStrings := make([]mailemail.ID, len(emailList))
	for i, em := range emailList {
		idStrings[i] = mailemail.ID(em.ID)
	}
	if err := c.newMessageStore().Prefetch(idStrings); err != nil {
		slog.Warn("some messages in folder could not be downloaded",
			slog.String("folder", folderName), slog.Any("error", err))
	}
	if err := syncJMAPFlaggedState(cacheDir, emailList); err != nil {
		slog.Warn("flagged state not synced after JMAP folder listing", slog.Any("error", err))
	}

	if err := folderindex.ReplaceAll(cacheDir, folderName, idStrings); err != nil {
		slog.Error("Failed to save folder index", slog.Any("error", err))
	}

	return idStrings, nil
}

func (c *client) Config() *cfg_g.Config {
	return c.config
}

func (c *client) RewriteRuleLabelCasing(label string) string {
	if err := c.init(); err != nil {
		return label
	}

	boxes := c.mailboxes()
	parts := strings.Split(label, "/")
	for n := len(parts); n > 0; n-- {
		prefix := strings.Join(parts[:n], "/")
		if _, ok := boxes.ids[prefix]; ok {
			return label
		}
		match := ""
		for path := range boxes.ids {
			if !strings.EqualFold(path, prefix) {
				continue
			}
			if match != "" {
				return label
			}
			match = path
		}
		if match != "" {
			return match + label[len(prefix):]
		}
	}
	return label
}

func (c *client) inboxName() string {
	return "Inbox"
}

func (c *client) BackendType() string { return "jmap" }

// Capabilities declares that JMAP folders carry a server role, which
// GetLabelItems fills in. Every other fact is the conventional default:
// system folders are discovered from the listing, spam is the configured
// folder, removal trashs the original, and IDs survive a move.
func (c *client) Capabilities() mailclient.Capabilities {
	return mailclient.Capabilities{FoldersHaveRoles: true}
}

// InboxFolder is the account's inbox, as the server names it.
func (c *client) InboxFolder() label.Folder {
	return label.FromServer(c.inboxName())
}

// A training run snapshots all IDs before any messages can be filed.
func (c *client) allFolderIDs(q *email.Query) ([]jmap.ID, error) {
	q.Limit = batchLimit
	q.CalculateTotal = true
	var ids []jmap.ID
	seen := map[jmap.ID]bool{}
	for {
		q.Position = int64(len(ids))
		req := &jmap.Request{}
		req.Invoke(q)
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		page, err := queryResponseIDs(resp)
		if err != nil {
			return nil, err
		}
		for _, id := range page {
			if seen[id] {
				return nil, fmt.Errorf("JMAP repeated a message while listing spam")
			}
			seen[id] = true
			ids = append(ids, id)
		}
		var total uint64
		for _, inv := range resp.Responses {
			if r, ok := inv.Args.(*email.QueryResponse); ok {
				total = r.Total
			}
		}
		if len(page) == 0 || (total > 0 && uint64(len(ids)) >= total) || (total == 0 && len(page) < batchLimit) {
			return ids, nil
		}
	}
}
