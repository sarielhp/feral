package jmap

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/email"
	"git.sr.ht/~rockorager/go-jmap/mail/thread"

	"github.com/sarielhp/feral/cfg_acc"
	mailemail "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// ConversationCandidates is the server's thread of id: Email/get for its
// threadId, Thread/get for the thread's members, Email/get for their
// mailboxes. Candidates only -- the caller decides membership by the
// header rule. No body is downloaded here, so a failure caches nothing.
func (c *client) ConversationCandidates(ctx context.Context, id mailemail.ID) ([]cfg_acc.MessageFolderRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := c.initContext(ctx); err != nil {
		return nil, err
	}
	seed, err := c.fetchEmailDetailsContext(ctx, []jmap.ID{jmap.ID(id)}, []string{"id", "threadId"})
	if err != nil {
		return nil, fmt.Errorf("conversation candidates for %s: %w", id, err)
	}
	if len(seed) == 0 || seed[0].ThreadID == "" {
		return nil, fmt.Errorf("%w: %s", mailclient.ErrMessageGone, id)
	}
	members, err := c.threadEmailIDs(ctx, seed[0].ThreadID)
	if err != nil {
		return nil, err
	}
	return c.refsWithFolders(ctx, members)
}

// threadEmailIDs is Thread/get for one thread.
func (c *client) threadEmailIDs(ctx context.Context, threadID jmap.ID) ([]jmap.ID, error) {
	req := &jmap.Request{Context: ctx}
	req.Invoke(&thread.Get{
		Account:    c.accID,
		IDs:        []jmap.ID{threadID},
		Properties: []string{"emailIds"},
	})
	resp, err := executeJMAPOpWithRetry(ctx, "get thread", func() (*jmap.Response, error) {
		return c.client.Do(req)
	})
	if err != nil {
		return nil, fmt.Errorf("thread/get: %w", err)
	}
	for _, inv := range resp.Responses {
		switch r := inv.Args.(type) {
		case *thread.GetResponse:
			for _, th := range r.List {
				if th != nil && th.ID == threadID {
					return th.EmailIDs, nil
				}
			}
			return nil, fmt.Errorf("%w: thread %s", mailclient.ErrMessageGone, threadID)
		case *jmap.MethodError:
			return nil, fmt.Errorf("thread/get: %s", r.Error())
		}
	}
	return nil, fmt.Errorf("thread/get: the server sent no thread response")
}

// RecentWith is Email/query per side of the conversation: from addr
// since the window, and from each own address to addr (To, Cc and Bcc
// separately, which a FilterCondition's ANDed fields cannot OR). The
// caller re-checks sender, recipients and date over the bodies.
func (c *client) RecentWith(ctx context.Context, addr string, own []string, since time.Time, limit int) ([]cfg_acc.MessageFolderRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if addr == "" {
		return nil, fmt.Errorf("recent with: empty address")
	}
	if err := c.initContext(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 200
	}
	// After is strict and JMAP dates are whole seconds, so ask from a
	// second early: the caller's exact window check decides the boundary.
	after := since.Add(-time.Second).UTC()
	seen := make(map[jmap.ID]bool)
	var ids []jmap.ID
	// Every filter runs, each bounded by limit: stopping at the first
	// filter that fills the limit would let the from-addr hits starve
	// the owner's own replies out of the merged set entirely.
	for _, filter := range recentFilters(addr, own, after) {
		page, err := c.queryLatestEmailIDs(ctx, filter, limit)
		if err != nil {
			return nil, fmt.Errorf("recent with %s: %w", addr, err)
		}
		for _, id := range page {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return c.recentRefsWithFolders(ctx, ids, limit)
}

// recentRefsWithFolders is ids ranked newest first by receivedAt and
// truncated to limit, with each one's folder: merging the per-filter
// newest-first pages still needs the limit applied across the union,
// not per filter.
func (c *client) recentRefsWithFolders(ctx context.Context, ids []jmap.ID, limit int) ([]cfg_acc.MessageFolderRef, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := c.fetchEmailDetailsContext(ctx, ids, []string{"id", "mailboxIds", "receivedAt"})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(list, func(a, b *email.Email) int {
		if c := receivedAtOf(b).Compare(receivedAtOf(a)); c != 0 {
			return c
		}
		return strings.Compare(string(a.ID), string(b.ID))
	})
	if len(list) > limit {
		list = list[:limit]
	}
	boxes := c.mailboxes()
	idToName := make(map[jmap.ID]string, len(boxes.ids))
	for name, id := range boxes.ids {
		idToName[id] = name
	}
	return buildAccountFolderRefs(list, idToName), nil
}

func receivedAtOf(em *email.Email) time.Time {
	if em == nil || em.ReceivedAt == nil {
		return time.Time{}
	}
	return *em.ReceivedAt
}

func recentFilters(addr string, own []string, after time.Time) []*email.FilterCondition {
	filters := []*email.FilterCondition{{From: addr, After: &after}}
	for _, ownAddr := range own {
		if ownAddr == "" {
			continue
		}
		filters = append(filters,
			&email.FilterCondition{From: ownAddr, To: addr, After: &after},
			&email.FilterCondition{From: ownAddr, Cc: addr, After: &after},
			&email.FilterCondition{From: ownAddr, Bcc: addr, After: &after},
		)
	}
	return filters
}

// refsWithFolders is ids with the folder each sits in, from one
// Email/get for their mailboxIds against the loaded mailbox names.
func (c *client) refsWithFolders(ctx context.Context, ids []jmap.ID) ([]cfg_acc.MessageFolderRef, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := c.fetchEmailDetailsContext(ctx, ids, []string{"id", "mailboxIds"})
	if err != nil {
		return nil, err
	}
	boxes := c.mailboxes()
	idToName := make(map[jmap.ID]string, len(boxes.ids))
	for name, id := range boxes.ids {
		idToName[id] = name
	}
	return buildAccountFolderRefs(list, idToName), nil
}
