package outlook

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/mailclient"
)

type graphMessage struct {
	ID               string     `json:"id"`
	IsRead           bool       `json:"isRead"`
	ReceivedDateTime time.Time  `json:"receivedDateTime"`
	Flag             *graphFlag `json:"flag"`
}

// graphFlag is Graph's follow-up flag on a message; FlagStatus is
// "flagged", "complete" or "notFlagged".
type graphFlag struct {
	FlagStatus string `json:"flagStatus"`
}

// syncOutlookFlaggedState records the flag state a Graph listing
// reported into the cache index. A failure is logged, not returned:
// the listing succeeded, and the flag lane can be resynced by the
// next one.
func syncOutlookFlaggedState(cacheDir cachedir.Account, flagged map[email.ID]bool) {
	if err := msg.SetFlaggedBatch(cacheDir, flagged); err != nil {
		slog.Error("Failed to save flagged state after Outlook sync", slog.Any("error", err))
	}
}

// graphThrottleRetries is how many times a throttled download waits and tries
// again. Graph throttling is transient and it tells us how long to wait, so
// giving up on the first 429 discards a message the server was willing to send.
const graphThrottleRetries = 3
const maxMessageDownloadBytes = 50 * 1024 * 1024 // 50MB ceiling

func (c *client) downloadRawMessage(messageID email.ID) ([]byte, error) {
	return c.downloadRawMessageContext(context.Background(), messageID)
}

func (c *client) downloadRawMessageContext(ctx context.Context, messageID email.ID) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	urlStr := fmt.Sprintf("https://graph.microsoft.com/v1.0/me/messages/%s/$value", url.PathEscape(string(messageID)))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		lr := io.LimitReader(resp.Body, maxMessageDownloadBytes+1)
		data, readErr := io.ReadAll(lr)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if int64(len(data)) > maxMessageDownloadBytes {
			return nil, fmt.Errorf("message download exceeded maximum allowed size (%d bytes)", maxMessageDownloadBytes)
		}
		if !looksLikeMIME(resp.Header.Get("Content-Type"), data) {
			return nil, fmt.Errorf("download of message %s answered 200 with something that is not a message (Content-Type %q)",
				messageID, resp.Header.Get("Content-Type"))
		}
		return data, nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	_ = resp.Body.Close()
	return nil, fmt.Errorf("failed to download raw message %s, status %d: %s",
		messageID, resp.StatusCode, strings.TrimSpace(string(body)))
}

// looksLikeMIME reports whether a 200 from $value is a message: one that
// begins with a header field and is not labelled JSON or HTML. A captive
// portal or a broken proxy answers 200 with a page, and msgstore caches
// whatever the fetch returns, so that page used to be stored -- and shown
// from then on -- as the message. (Not checked against live Graph: if it
// ever labelled a message JSON or HTML, that message would fail to download.)
func looksLikeMIME(contentType string, data []byte) bool {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if mediaType == "application/json" || mediaType == "text/html" {
		return false
	}
	first, _, _ := bytes.Cut(data, []byte("\n"))
	name, _, found := bytes.Cut(first, []byte(":"))
	if !found || len(name) == 0 {
		return false
	}
	for _, b := range name {
		if b < '!' || b > '~' { // RFC 5322 field-name: printable ASCII
			return false
		}
	}
	return true
}

// decodeGraphAnswer reads a mutator's 2xx answer into out (nil discards it).
// An empty body is Graph's 202 or 204; anything else must be JSON. A captive
// portal's 200 page, or an answer cut off mid-read, used to be taken as
// success on the status alone: a move, delete, mark or send that never
// reached Graph -- or whose result, a moved message's new ID, was lost --
// was reported done.
func decodeGraphAnswer(resp *http.Response, what string, out any) error {
	if out == nil {
		out = &struct{}{}
	}
	// A PATCH or copy answers with the whole message entity; bound it.
	err := decodeJSONBody(io.LimitReader(resp.Body, maxMessageDownloadBytes), out)
	if err == nil || (err == io.EOF && (resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent)) {
		return nil
	}
	return fmt.Errorf("%s: status %d, but the answer is not Graph's: %w", what, resp.StatusCode, err)
}

// graphRetryAfter reports how long to wait before retrying, and whether the
// response was a throttle at all. Graph sends Retry-After with a 429; without
// it, a short default still spreads the retries out.
func graphRetryAfter(resp *http.Response) (time.Duration, bool) {
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable {
		return 0, false
	}
	if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second, true
	}
	return 2 * time.Second, true
}

func (c *client) fetchFolderMessages(folderID string, limit int) ([]graphMessage, error) {
	pageTop := limit
	if pageTop > 1000 {
		pageTop = 1000
	}
	urlStr := fmt.Sprintf("https://graph.microsoft.com/v1.0/me/mailFolders/%s/messages?$top=%d&$select=id,isRead,receivedDateTime,flag", url.PathEscape(folderID), pageTop)
	var all []graphMessage
	seenPages := map[string]bool{}
	for urlStr != "" && len(all) < limit {
		if seenPages[urlStr] {
			return nil, fmt.Errorf("repeated Outlook messages page")
		}
		seenPages[urlStr] = true
		page, nextLink, err := c.fetchFolderMessagePage(urlStr)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		urlStr = nextLink
	}
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

func (c *client) fetchFolderMessagePage(urlStr string) ([]graphMessage, string, error) {
	return fetchGraphPage[graphMessage](c.client, urlStr, "messages")
}

func (c *client) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	return c.fetchFolder(folder, max(c.config.Limit, 0))
}

func (c *client) fetchFolder(folder label.Folder, limit int) ([]email.ID, error) {
	folderName := folder.String()
	if err := c.init(); err != nil {
		return nil, err
	}

	folderID, err := c.getFolderID(folderName)
	if err != nil {
		return nil, err
	}

	if limit < 0 {
		limit = math.MaxInt
	}
	if limit == 0 {
		limit = 100
	}

	slog.Info("FetchAndDownloadEmails: querying mailbox", slog.String("folder", folderName), slog.String("folderID", folderID))
	messages, err := c.fetchFolderMessages(folderID, limit)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		if err := folderindex.ReplaceAll(c.config.AccountCache, folderName, []email.ID{}); err != nil {
			return nil, err
		}
		return nil, nil
	}

	cacheDir := c.config.AccountCache
	ids := make([]email.ID, len(messages))
	for i, msgItem := range messages {
		ids[i] = email.ID(msgItem.ID)
	}
	if err := cache.UpdateReadState(cacheDir, func(state map[email.ID]bool) {
		for _, msgItem := range messages {
			state[email.ID(msgItem.ID)] = msgItem.IsRead
		}
	}); err != nil {
		slog.Error("Failed to save read state after Outlook sync", slog.Any("error", err))
	}

	_ = os.MkdirAll(filepath.Join(cacheDir.Path(), "messages"), 0700)
	slog.Info("Refreshing Outlook email cache", slog.Int("count", len(ids)), slog.String("folder", folderName))
	if err := c.newMessageStore().Prefetch(ids); err != nil {
		slog.Warn("some messages in folder could not be downloaded",
			slog.String("folder", folderName), slog.Any("error", err))
	}
	flagged := make(map[email.ID]bool, len(messages))
	for _, msgItem := range messages {
		flagged[email.ID(msgItem.ID)] = msgItem.Flag != nil && msgItem.Flag.FlagStatus == "flagged"
	}
	syncOutlookFlaggedState(cacheDir, flagged)

	if err := folderindex.ReplaceAll(cacheDir, folderName, ids); err != nil {
		slog.Error("FetchAndDownloadEmails: ReplaceAll failed", slog.String("folder", folderName), slog.Any("error", err))
	}

	return ids, nil
}

func (c *client) postGraphWithRetry(ctx context.Context, urlStr string, bodyBytes []byte) (*http.Response, error) {
	for attempt := range graphThrottleRetries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlStr, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		retryAfter, throttled := graphRetryAfter(resp)
		if !throttled || attempt == graphThrottleRetries-1 {
			return resp, nil
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if retryAfter > maxThrottleWait {
			retryAfter = maxThrottleWait
		}
		slog.Debug("throttled by Graph, waiting before retry",
			slog.String("url", urlStr), slog.Duration("wait", retryAfter))
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(retryAfter):
		}
	}
	return nil, fmt.Errorf("post to %s failed after %d retries", urlStr, graphThrottleRetries)
}

func (c *client) moveSingleEmail(messageID email.ID, destFolderID string) (email.ID, error) {
	bodyBytes, _ := json.Marshal(map[string]string{
		"destinationId": destFolderID,
	})
	urlStr := fmt.Sprintf("https://graph.microsoft.com/v1.0/me/messages/%s/move", url.PathEscape(string(messageID)))
	resp, err := c.postGraphWithRetry(context.Background(), urlStr, bodyBytes)
	if err != nil {
		return "", err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		b := readErrorBody(resp.Body)
		gse := graphStatusError{msg: fmt.Sprintf("move failed: status %d: %s", resp.StatusCode, b), status: resp.StatusCode}
		if resp.StatusCode == http.StatusNotFound {
			gse.err = mailclient.ErrMessageGone
		}
		return "", gse
	}
	var res struct {
		ID string `json:"id"`
	}
	if err := decodeGraphAnswer(resp, "move", &res); err != nil {
		return "", err
	}
	if res.ID != "" {
		return email.ID(res.ID), nil
	}
	return "", fmt.Errorf("move returned no message ID")
}

// DeleteMessages permanently deletes messages with Graph's permanentDelete,
// so they do not land in Deleted Items or Recoverable Items.
func (c *client) DeleteMessages(messageIDs []email.ID, _ label.Folder) error {
	if err := c.init(); err != nil {
		return err
	}
	var failed []email.ID
	var firstErr error
	for _, id := range messageIDs {
		urlStr := fmt.Sprintf("https://graph.microsoft.com/v1.0/me/messages/%s/permanentDelete", url.PathEscape(string(id)))
		resp, err := c.postGraphWithRetry(context.Background(), urlStr, nil)
		if err != nil {
			failed = append(failed, id)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		err = graphActionAnswer(resp, "permanent delete failed")
		_ = resp.Body.Close()
		if err != nil {
			failed = append(failed, id)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if firstErr != nil {
		return &mailclient.PartialMoveError{Failed: failed, Err: firstErr}
	}
	return nil
}

// graphActionAnswer checks Graph's answer to an action that creates or
// changes something -- a permanentDelete, a folder rename or delete, a rule
// create or delete. Graph answers 204 with no body to deletes, 201 with the
// created entity to a rule create, and 200 with the changed entity
// elsewhere; a 200 or 201 is accepted only when its body decodes as Graph
// JSON, so a captive portal's HTML page is an error rather than a change
// reported done. what names the action in the status error.
func graphActionAnswer(resp *http.Response, what string) error {
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusCreated, http.StatusOK:
		return decodeGraphAnswer(resp, what, nil)
	}
	return fmt.Errorf("%s: status %d: %s", what, resp.StatusCode, readErrorBody(resp.Body))
}

func (c *client) MoveEmail(messageIDs []email.ID, _ label.Folder, dest label.Folder) error {
	if err := c.init(); err != nil {
		return err
	}
	destFolderID, err := c.folderIDCreating(dest)
	if err != nil {
		return err
	}
	var failed []email.ID
	var firstErr error
	for _, id := range messageIDs {
		if _, err := c.moveSingleEmail(id, destFolderID); err != nil {
			failed = append(failed, id)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if firstErr != nil {
		return &mailclient.PartialMoveError{Failed: failed, Err: firstErr}
	}
	return nil
}

// copySingleEmail copies a message and returns the copy's ID.
func (c *client) copySingleEmail(messageID email.ID, destFolderID string) (email.ID, error) {
	bodyBytes, _ := json.Marshal(map[string]string{
		"destinationId": destFolderID,
	})
	urlStr := fmt.Sprintf("https://graph.microsoft.com/v1.0/me/messages/%s/copy", url.PathEscape(string(messageID)))
	resp, err := c.postGraphWithRetry(context.Background(), urlStr, bodyBytes)
	if err != nil {
		return "", err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		b := readErrorBody(resp.Body)
		return "", fmt.Errorf("copy failed: status %d: %s", resp.StatusCode, b)
	}
	var res struct {
		ID string `json:"id"`
	}
	if err := decodeGraphAnswer(resp, "copy", &res); err != nil {
		return "", err
	}
	if res.ID == "" {
		return "", fmt.Errorf("copy returned no message ID")
	}
	return email.ID(res.ID), nil
}

// IndexesCopies marks a backend whose copies have IDs of their own; see
// mailclient.CopyIndexer.
func (c *client) IndexesCopies() {}

func (c *client) CopyEmail(messageIDs []email.ID, _ label.Folder, dest label.Folder) error {
	destLabelName := dest.String()
	if err := c.init(); err != nil {
		return err
	}
	destFolderID, err := c.folderIDCreating(dest)
	if err != nil {
		return err
	}
	var failed, copies []email.ID
	var firstErr error
	for _, id := range messageIDs {
		copyID, err := c.copySingleEmail(id, destFolderID)
		switch {
		case err != nil:
			failed = append(failed, id)
			if firstErr == nil {
				firstErr = err
			}
		case copyID != "":
			copies = append(copies, copyID)
		}
	}
	if err := folderindex.AppendBatch(c.config.AccountCache, destLabelName, copies); err != nil {
		c.rep.Warnf("Indexing %d copied message(s) under %s failed: %v\n", len(copies), destLabelName, err)
	}
	if firstErr != nil {
		return &mailclient.PartialMoveError{Failed: failed, Err: firstErr}
	}
	return nil
}

func (c *client) MoveToInbox(messageIDs []email.ID, source label.Folder) error {
	return c.MoveEmail(messageIDs, source, label.FromServer("Inbox"))
}

func (c *client) MoveAllSpam(dest label.Folder) error {
	destLabel := dest.String()
	if err := c.init(); err != nil {
		return err
	}
	spamFolder, err := c.spamFolder()
	if err != nil {
		return err
	}
	// Never escalate a move into a permanent purge. This was previously silent.
	if strings.EqualFold(spamFolder, destLabel) {
		return fmt.Errorf("spam_learn is set to %q, which is the spam folder itself; refusing to silently purge it. Run 'feral spam del' to delete deliberately, or set spam_learn to a different folder", destLabel)
	}

	moved, err := c.eachSpamBatch(spamFolder, func(ids []email.ID) (int, error) {
		if moveErr := c.MoveEmail(ids, label.FromServer(spamFolder), dest); moveErr != nil {
			return 0, moveErr
		}
		return len(ids), nil
	})
	if err != nil {
		return err
	}
	if moved == 0 {
		c.rep.Infof("Outlook Junk folder is empty.\n")
	}
	return nil
}

func (c *client) DeleteAllSpam() error {
	if err := c.init(); err != nil {
		return err
	}
	spamFolder, err := c.spamFolderToEmpty()
	if err != nil {
		return err
	}
	destroyedCount, err := c.eachSpamBatch(spamFolder, func(ids []email.ID) (int, error) {
		return c.destroyBatch(ids), nil
	})
	if err != nil {
		return err
	}
	if destroyedCount == 0 {
		c.rep.Infof("Outlook Junk folder is already empty.\n")
		return nil
	}
	c.rep.Successf("Successfully purged %d spam emails permanently from Outlook server.\n", destroyedCount)
	return nil
}

// destroyBatch permanently deletes each message and returns how many the server confirmed.
func (c *client) destroyBatch(ids []email.ID) int {
	c.rep.Infof("Permanently destroying %d message(s) in Outlook Junk folder...\n", len(ids))
	destroyed := 0
	for _, id := range ids {
		urlStr := fmt.Sprintf("https://graph.microsoft.com/v1.0/me/messages/%s/permanentDelete", url.PathEscape(string(id)))
		resp, err := c.postGraphWithRetry(context.Background(), urlStr, nil)
		if err != nil {
			continue
		}
		if graphActionAnswer(resp, "permanent delete failed") == nil {
			destroyed++
		}
		_ = resp.Body.Close()
	}
	return destroyed
}

func (c *client) MarkAsRead(messageIDs []email.ID) error {
	return c.setRead(messageIDs, true)
}

func (c *client) MarkAsUnread(messageIDs []email.ID) error {
	return c.setRead(messageIDs, false)
}

// setRead sets or clears isRead on each message. Graph has no batch PATCH, so
// the messages go one request at a time, stopping at the first failure.
func (c *client) setRead(messageIDs []email.ID, read bool) error {
	if err := c.init(); err != nil {
		return err
	}
	for _, id := range messageIDs {
		bodyBytes, _ := json.Marshal(map[string]bool{
			"isRead": read,
		})
		if err := c.patchMessage(id, bodyBytes, "set read state"); err != nil {
			return err
		}
	}
	return nil
}

func (c *client) SetFlagged(messageIDs []email.ID, flagged bool) error {
	if len(messageIDs) == 0 {
		return nil
	}
	if err := c.init(); err != nil {
		return err
	}
	status, what := "notFlagged", "unflagged"
	if flagged {
		status, what = "flagged", "flagged"
	}
	bodyBytes, _ := json.Marshal(map[string]any{
		"flag": map[string]string{"flagStatus": status},
	})
	var failed []email.ID
	var firstErr error
	for _, id := range messageIDs {
		if err := c.patchMessage(id, bodyBytes, "set flag status"); err != nil {
			failed = append(failed, id)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if len(failed) > 0 {
		return &mailclient.PartialMoveError{Failed: failed, Err: firstErr, What: what}
	}
	return nil
}

// patchMessage PATCHes one message with bodyBytes and reports Graph's
// answer as an error unless it accepted the change: a failure status,
// or a 2xx whose body is not Graph's JSON.
func (c *client) patchMessage(id email.ID, bodyBytes []byte, what string) error {
	req, err := http.NewRequest(http.MethodPatch, fmt.Sprintf("https://graph.microsoft.com/v1.0/me/messages/%s", url.PathEscape(string(id))), bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("outlook %s returned status %d: %s", what, resp.StatusCode, readErrorBody(resp.Body))
	}
	return decodeGraphAnswer(resp, what, nil)
}

func (c *client) UploadRawEmail(rawBytes []byte, target label.Folder) (email.ID, error) {
	targetLabel := target.String()
	if err := c.init(); err != nil {
		return "", err
	}

	targetFolderID, err := c.folderIDCreating(target)
	if err != nil {
		return "", fmt.Errorf("upload target folder %q: %w", targetLabel, err)
	}

	b64Content := base64.StdEncoding.EncodeToString(rawBytes)
	req, err := http.NewRequest(http.MethodPost, "https://graph.microsoft.com/v1.0/me/messages", strings.NewReader(b64Content))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "text/plain")

	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		b := readErrorBody(resp.Body)
		return "", fmt.Errorf("upload raw email returned status %d: %s", resp.StatusCode, b)
	}

	var res struct {
		ID string `json:"id"`
	}
	if decodeErr := decodeJSONBody(resp.Body, &res); decodeErr != nil {
		return "", decodeErr
	}

	if res.ID == "" {
		return "", fmt.Errorf("upload returned no draft ID")
	}
	id, err := c.moveSingleEmail(email.ID(res.ID), targetFolderID)
	if refused(err) {
		c.discardDraft(email.ID(res.ID))
	}
	return id, err
}

// graphStatusError is a request Graph answered with a failure status. err,
// when set, is what the status means in mailclient terms -- a move's 404 is
// ErrMessageGone -- and Unwrap exposes it without losing the status refused
// reads.
type graphStatusError struct {
	msg    string
	status int
	err    error
}

func (e graphStatusError) Error() string { return e.msg }

func (e graphStatusError) Unwrap() error { return e.err }

// refused reports whether err is Graph's answer that it did not act: a 4xx,
// or a 503 the throttle retries gave up on. After any other failure -- the
// connection, a 5xx, an unreadable answer -- it may have acted.
func refused(err error) bool {
	var gse graphStatusError
	return errors.As(err, &gse) && !mailclient.ServerMayHaveActed(gse.status)
}

// discardDraft deletes the draft an upload created before Graph refused
// to file it; left, every failed attempt -- and its retry -- added one to
// Drafts. Called only on a refusal: after an ambiguous failure the draft
// may be the moved message, which keeps its ID under immutable IDs, and
// deleting it would delete that message. A send creates no draft any
// more (SendEmail posts to /me/sendMail), so this is the upload's alone.
func (c *client) discardDraft(id email.ID) {
	if err := c.DeleteMessages([]email.ID{id}, label.Folder{}); err != nil {
		c.rep.Warnf("The draft %s left by the failed attempt could not be removed: %v\n", id, err)
	}
}

// SendEmail sends rawBytes as MIME through Graph's /me/sendMail, which
// keeps the message's headers as written. The draft path it replaces --
// create a draft at POST /me/messages, then POST /messages/{id}/send --
// dropped them: live, the delivered message and the Sent Items copy both
// carried References and In-Reply-To empty, so a reply never threaded in
// a header-based client. Nothing used the draft's ID (SendEmail returns
// only an error), so no caller changes.
func (c *client) SendEmail(rawBytes []byte) error {
	if err := c.init(); err != nil {
		return err
	}

	b64Content := base64.StdEncoding.EncodeToString(rawBytes)
	req, err := http.NewRequest(http.MethodPost, "https://graph.microsoft.com/v1.0/me/sendMail", strings.NewReader(b64Content))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain")

	resp, err := c.client.Do(req)
	if err != nil {
		if errors.Is(err, mailclient.ErrInteractiveAuthRequired) || errors.Is(err, errTokenUnavailable) {
			// No token, so no request reached Graph: the message was
			// certainly not sent, and an outbox flush must leave it
			// queued rather than hold it as may-have-been-sent.
			return err
		}
		// The one request that sends is gone unanswered -- a reset, a
		// cut-off or a timeout after connecting: the message may have
		// gone out, and is marked so an outbox flush does not send it
		// twice. A dial failure is recognised as offline by the caller
		// beneath this wrap.
		return fmt.Errorf("%w: sendMail: %w", mailclient.ErrSendOutcomeUnknown, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		b := readErrorBody(resp.Body)
		sendErr := fmt.Errorf("sendMail returned status %d: %s", resp.StatusCode, b)
		if mailclient.ServerMayHaveActed(resp.StatusCode) {
			return fmt.Errorf("%w: %w", mailclient.ErrSendOutcomeUnknown, sendErr)
		}
		return sendErr
	}
	if err := decodeGraphAnswer(resp, "sendMail", nil); err != nil {
		return fmt.Errorf("%w: %w", mailclient.ErrSendOutcomeUnknown, err)
	}
	return nil
}
