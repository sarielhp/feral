package imap

import (
	"context"
	"errors"
	"fmt"
	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"io"
	"log/slog"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// ConversationCandidates is every server message naming one of the
// closure's header IDs (Message-ID, In-Reply-To, References), found by
// per-folder HEADER searches driven to a fixpoint: a candidate's own
// header IDs join the set and are searched in turn, so a truncated
// References chain resolves here as it does in the cache. Every message
// found contributes its envelope, which is where its header IDs come
// from (ENVELOPE carries no References, so the headers are fetched
// separately -- see linkHeaders). The caller still decides membership
// by the same header rule over the union; these are candidates. No body
// is downloaded here, so a failure caches nothing.
func (c *client) ConversationCandidates(ctx context.Context, id email.ID) ([]cfg_acc.MessageFolderRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ref, err := parseID(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", mailclient.ErrMessageGone, id)
	}
	seedIDs, err := c.seedHeaderIDs(ctx, ref)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if errors.Is(err, errNotFound) || isNonexistentFolder(err) {
			return nil, fmt.Errorf("%w: %s: %w", mailclient.ErrMessageGone, id, err)
		}
		return nil, err
	}
	if len(seedIDs) == 0 {
		return nil, fmt.Errorf("%w: %s has no thread headers", mailclient.ErrMessageGone, id)
	}
	folders, err := c.listedFolders(ctx)
	if err != nil {
		return nil, err
	}
	searched := make(map[email.HeaderID]bool)
	found := make(map[email.ID]cfg_acc.MessageFolderRef)
	frontier := seedIDs
	for len(frontier) > 0 {
		frontier, err = c.searchHeaderRound(ctx, folders, frontier, searched, found)
		if err != nil {
			return nil, err
		}
	}
	refs := make([]cfg_acc.MessageFolderRef, 0, len(found))
	for _, r := range found {
		refs = append(refs, r)
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].MessageID < refs[j].MessageID })
	return refs, nil
}

// seedHeaderIDs is one message's thread header IDs, from its headers.
func (c *client) seedHeaderIDs(ctx context.Context, ref messageRef) ([]email.HeaderID, error) {
	var ids []email.HeaderID
	err := c.locked(ctx, func(_ context.Context, conn *imapclient.Client) error {
		data, selErr := selectFolder(conn, ref.folder)
		if selErr != nil {
			if isNonexistentFolder(selErr) {
				return fmt.Errorf("%w: %w", errNotFound, selErr)
			}
			return selErr
		}
		if err := checkValidity(ref, data); err != nil {
			return err
		}
		headers, err := fetchLinkHeaders(conn, []goimap.UID{ref.uid})
		if err != nil {
			return err
		}
		ids = linkIDs(headers[ref.uid])
		return nil
	})
	return ids, err
}

// searchHeaderRound searches every frontier header ID the server has
// not been asked about yet, in every selectable folder, recording each
// hit and returning the candidates' header IDs as the next frontier.
// A folder that fails is skipped, as in collectEntries; when every
// folder tried failed it returns an error instead, so a total failure
// does not read as an empty candidate set.
func (c *client) searchHeaderRound(ctx context.Context, folders []folderInfo, frontier []email.HeaderID, searched map[email.HeaderID]bool, found map[email.ID]cfg_acc.MessageFolderRef) ([]email.HeaderID, error) {
	var fresh []email.HeaderID
	for _, hid := range frontier {
		folded := hid.Folded()
		if searched[folded] {
			continue
		}
		searched[folded] = true
		fresh = append(fresh, hid)
	}
	if len(fresh) == 0 {
		return nil, nil
	}
	var next []email.HeaderID
	var failures []error
	attempted := 0
	for _, folder := range folders {
		if !folder.selectable() || folder.nonexistent() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		attempted++
		hits, err := c.folderHeaderHits(ctx, folder.name, fresh)
		if err != nil {
			// A folder that cannot be examined is skipped with a
			// warning: one bad folder should not hide the rest of an
			// account-wide answer.
			slog.Warn("conversation candidates: skipping folder", slog.String("folder", folder.name), slog.Any("error", err))
			failures = append(failures, fmt.Errorf("folder %q: %w", folder.name, err))
			continue
		}
		for _, hit := range hits {
			found[hit.id] = cfg_acc.MessageFolderRef{MessageID: hit.id, Folder: folder.name}
			next = append(next, hit.ids...)
		}
	}
	if attempted > 0 && len(failures) == attempted {
		return nil, fmt.Errorf("conversation candidates: every folder failed: %w", errors.Join(failures...))
	}
	return next, nil
}

type headerHit struct {
	ref messageRef
	id  email.ID
	ids []email.HeaderID
}

// folderHeaderHits is one folder's messages naming any of hids, for any
// of the three fields, with each hit's own header IDs.
func (c *client) folderHeaderHits(ctx context.Context, folder string, hids []email.HeaderID) ([]headerHit, error) {
	var hits []headerHit
	err := c.locked(ctx, func(_ context.Context, conn *imapclient.Client) error {
		data, err := selectFolder(conn, folder)
		if err != nil {
			return err
		}
		uids, err := headerSearchUIDs(conn, hids)
		if err != nil {
			return err
		}
		headers, err := fetchLinkHeaders(conn, uids)
		if err != nil {
			return err
		}
		for _, uid := range uids {
			hdr, held := headers[uid]
			if !held {
				continue
			}
			minted, err := mintID(folder, data.UIDValidity, uid)
			if err != nil {
				return err
			}
			hits = append(hits, headerHit{
				ref: messageRef{folder: folder, uidValidity: data.UIDValidity, uid: uid},
				id:  minted,
				ids: linkIDs(hdr),
			})
		}
		return nil
	})
	return hits, err
}

// headerSearchUIDs is one folder's UIDs naming any hid in Message-ID,
// References or In-Reply-To: one UID SEARCH per (field, hid), unioned.
func headerSearchUIDs(conn *imapclient.Client, hids []email.HeaderID) ([]goimap.UID, error) {
	seen := make(map[goimap.UID]bool)
	var uids []goimap.UID
	for _, hid := range hids {
		for _, field := range []string{"Message-ID", "References", "In-Reply-To"} {
			criteria := &goimap.SearchCriteria{
				Header: []goimap.SearchCriteriaHeaderField{{Key: field, Value: string(hid)}},
			}
			found, err := uidSearch(conn, criteria)
			if err != nil {
				return nil, err
			}
			for _, uid := range found {
				if !seen[uid] {
					seen[uid] = true
					uids = append(uids, uid)
				}
			}
		}
	}
	return uids, nil
}

// linkHeaders is the three fields the thread links by, as the server
// reported them.
type linkHeaders struct {
	messageID  string
	references string
	inReplyTo  string
}

func linkIDs(h linkHeaders) []email.HeaderID {
	return email.ThreadIDs(&email.Email{
		MessageID:  email.HeaderID(h.messageID),
		References: h.references,
		InReplyTo:  h.inReplyTo,
	})
}

var linkHeaderSection = &goimap.FetchItemBodySection{
	Peek:         true,
	Specifier:    goimap.PartSpecifierHeader,
	HeaderFields: []string{"Message-ID", "References", "In-Reply-To"},
}

// fetchLinkHeaders reads those three headers for uids in the selected
// folder. ENVELOPE would carry Message-ID and In-Reply-To but no
// References, so the headers themselves are fetched -- a header section
// only, never a body.
func fetchLinkHeaders(conn *imapclient.Client, uids []goimap.UID) (map[goimap.UID]linkHeaders, error) {
	out := make(map[goimap.UID]linkHeaders, len(uids))
	if len(uids) == 0 {
		return out, nil
	}
	options := &goimap.FetchOptions{UID: true, BodySection: []*goimap.FetchItemBodySection{linkHeaderSection}, Envelope: true}
	cmd := conn.Fetch(goimap.UIDSetNum(uids...), options)
	for {
		msg := cmd.Next()
		if msg == nil {
			break
		}
		uid, hdr, err := readLinkHeaders(msg)
		if err != nil {
			_ = cmd.Close()
			return nil, err
		}
		if uid != 0 {
			out[uid] = hdr
		}
	}
	if err := cmd.Close(); err != nil {
		return nil, fmt.Errorf("fetch link headers: %w", err)
	}
	return out, nil
}

func readLinkHeaders(msg *imapclient.FetchMessageData) (goimap.UID, linkHeaders, error) {
	var uid goimap.UID
	var hdr linkHeaders
	for {
		item := msg.Next()
		if item == nil {
			break
		}
		switch item := item.(type) {
		case imapclient.FetchItemDataUID:
			uid = item.UID
		case imapclient.FetchItemDataEnvelope:
			if item.Envelope != nil {
				if hdr.messageID == "" {
					hdr.messageID = item.Envelope.MessageID
				}
				if hdr.inReplyTo == "" {
					hdr.inReplyTo = strings.Join(item.Envelope.InReplyTo, " ")
				}
			}
		case imapclient.FetchItemDataBodySection:
			if item.Literal == nil {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(item.Literal, 64*1024))
			if err != nil {
				return 0, hdr, fmt.Errorf("read link headers: %w", err)
			}
			parsed(data, &hdr)
		}
	}
	return uid, hdr, nil
}

func parsed(data []byte, hdr *linkHeaders) {
	m, err := mail.ReadMessage(strings.NewReader(string(data)))
	if err != nil {
		// A header section the server sent without a blank line still
		// parses field by field below via net/textproto through
		// ReadMIMEHeader; bare ReadMessage refuses it.
		if mh, herr := mail.ReadMessage(strings.NewReader(string(data) + "\r\n")); herr == nil {
			m = mh
		} else {
			return
		}
	}
	if v := m.Header.Get("Message-ID"); v != "" {
		hdr.messageID = v
	}
	if v := m.Header.Get("References"); v != "" {
		hdr.references = v
	}
	if v := m.Header.Get("In-Reply-To"); v != "" {
		hdr.inReplyTo = v
	}
}

// RecentWith is per folder: SEARCH SINCE (day precision, so two days
// early) with an OR over From addr and, per own address, To/Cc/Bcc addr;
// the TO-side hits are kept only when the envelope's From is one of the
// own addresses, as the plan requires.
func (c *client) RecentWith(ctx context.Context, addr string, own []string, since time.Time, limit int) ([]cfg_acc.MessageFolderRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if addr == "" {
		return nil, fmt.Errorf("recent with: empty address")
	}
	if limit <= 0 {
		limit = 200
	}
	folders, err := c.listedFolders(ctx)
	if err != nil {
		return nil, err
	}
	ownSet := make(map[string]bool, len(own))
	for _, o := range own {
		ownSet[strings.ToLower(strings.TrimSpace(o))] = true
	}
	var entries []latestEntry
	var failures []error
	attempted := 0
	for _, folder := range folders {
		if !folder.selectable() || folder.nonexistent() {
			continue
		}
		attempted++
		found, err := c.folderRecent(ctx, folder.name, addr, ownSet, since)
		if err != nil {
			slog.Warn("recent with: skipping folder", slog.String("folder", folder.name), slog.Any("error", err))
			failures = append(failures, fmt.Errorf("folder %q: %w", folder.name, err))
			continue
		}
		entries = append(entries, found...)
	}
	if attempted > 0 && len(failures) == attempted {
		return nil, fmt.Errorf("recent with %s: every folder failed: %w", addr, errors.Join(failures...))
	}
	// SEARCH answers ascending UIDs, so the merged hits are ranked by
	// internal date across every folder before the limit is applied:
	// truncating first would keep the oldest mail.
	sortNewestFirst(entries)
	if len(entries) > limit {
		entries = entries[:limit]
	}
	refs := make([]cfg_acc.MessageFolderRef, len(entries))
	for i, entry := range entries {
		refs[i] = cfg_acc.MessageFolderRef{MessageID: entry.id, Folder: entry.folder}
	}
	return refs, nil
}

func (c *client) folderRecent(ctx context.Context, folder, addr string, own map[string]bool, since time.Time) ([]latestEntry, error) {
	var entries []latestEntry
	err := c.locked(ctx, func(_ context.Context, conn *imapclient.Client) error {
		data, err := selectFolder(conn, folder)
		if err != nil {
			return err
		}
		uids, err := recentSearchUIDs(conn, addr, own, since)
		if err != nil {
			return err
		}
		var kept []goimap.UID
		for _, uid := range uids {
			from, held, envErr := envelopeFrom(conn, uid)
			if envErr != nil {
				return envErr
			}
			if !held {
				continue
			}
			if strings.EqualFold(from, addr) || own[from] {
				kept = append(kept, uid)
			}
		}
		metas, err := fetchMeta(conn, kept, false)
		if err != nil {
			return err
		}
		entries, err = mintEntries(folder, data.UIDValidity, metas)
		return err
	})
	if err == nil {
		sortNewestFirst(entries)
	}
	return entries, err
}

// recentSearchUIDs is the folder's UIDs matching the OR, with SINCE two
// days before the window for the day-precision fudge. One UID SEARCH
// per field, unioned here: go-imap encodes each Or pair as its own
// parenthesised group, and ANDing those groups together keeps only
// messages matching every alternative at once -- which is why the
// searches are separate.
func recentSearchUIDs(conn *imapclient.Client, addr string, _ map[string]bool, since time.Time) ([]goimap.UID, error) {
	sinceDay := since.Add(-48 * time.Hour)
	search := func(field, value string) (*goimap.SearchCriteria, error) {
		return &goimap.SearchCriteria{
			Since:  sinceDay,
			Header: []goimap.SearchCriteriaHeaderField{{Key: field, Value: value}},
		}, nil
	}
	_ = search
	seen := make(map[goimap.UID]bool)
	var uids []goimap.UID
	add := func(field, value string) error {
		criteria, _ := search(field, value)
		found, err := uidSearch(conn, criteria)
		if err != nil {
			return err
		}
		for _, uid := range found {
			if !seen[uid] {
				seen[uid] = true
				uids = append(uids, uid)
			}
		}
		return nil
	}
	if err := add("From", addr); err != nil {
		return nil, err
	}
	for _, field := range []string{"To", "Cc", "Bcc"} {
		if err := add(field, addr); err != nil {
			return nil, err
		}
	}
	return uids, nil
}

func envelopeFrom(conn *imapclient.Client, uid goimap.UID) (string, bool, error) {
	options := &goimap.FetchOptions{UID: true, Envelope: true}
	buffers, err := conn.Fetch(goimap.UIDSetNum(uid), options).Collect()
	if err != nil {
		return "", false, fmt.Errorf("fetch envelope for UID %d: %w", uid, err)
	}
	for _, buf := range buffers {
		if buf.Envelope == nil {
			continue
		}
		for _, a := range buf.Envelope.From {
			if v := strings.ToLower(a.Addr()); v != "" {
				return v, true, nil
			}
		}
	}
	return "", false, nil
}
