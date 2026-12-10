package outlook

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// graphConversationMessage is one message as the $filter answers carry
// it: enough to name its folder and, for the seed, its conversation.
type graphConversationMessage struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversationId"`
	ParentFolderID string `json:"parentFolderId"`
}

// ConversationCandidates is the server's thread of id: $select the
// seed's conversationId, then $filter the conversation. Unlike $search,
// $filter honours Prefer: IdType="ImmutableId" (the preference is set
// transport-wide for an immutable cache, and the fake in
// TestConversationCandidatesOutlook_PreferIsHonouredByFilter pins it),
// so no translation pass is needed -- and none is done: an ID this
// endpoint answered with is used as answered, which for a default-ID
// cache is the default ID, as elsewhere. No body is downloaded here.
func (c *client) ConversationCandidates(ctx context.Context, id email.ID) ([]cfg_acc.MessageFolderRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := c.init(); err != nil {
		return nil, err
	}
	seedURL := fmt.Sprintf("https://graph.microsoft.com/v1.0/me/messages/%s?$select=id,conversationId", url.PathEscape(string(id)))
	var seed graphConversationMessage
	if err := c.graphGetJSON(ctx, seedURL, "reading the seed's conversation", &seed); err != nil {
		if isGraphNotFound(err) {
			return nil, fmt.Errorf("%w: %s", mailclient.ErrMessageGone, id)
		}
		return nil, err
	}
	if seed.ConversationID == "" {
		return nil, fmt.Errorf("%w: %s has no conversation", mailclient.ErrMessageGone, id)
	}
	filterURL := "https://graph.microsoft.com/v1.0/me/messages?$top=100&$select=id,conversationId,parentFolderId" +
		"&$filter=conversationId%20eq%20" + url.QueryEscape("'"+escapeODataString(seed.ConversationID)+"'")
	members, err := c.fetchConversationPage(ctx, filterURL)
	if err != nil {
		return nil, err
	}
	return c.conversationRefs(ctx, members)
}

// RecentWith is one $filter over the window from the backend's
// receivedDateTime (Graph's arrival time): from addr, or from an own
// address to addr. $filter takes no ordering, so the newest limit are
// kept by receivedDateTime after the fetch, highest first so the cut
// keeps the newest.
func (c *client) RecentWith(ctx context.Context, addr string, own []string, since time.Time, limit int) ([]cfg_acc.MessageFolderRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if addr == "" {
		return nil, fmt.Errorf("recent with: empty address")
	}
	if err := c.init(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 200
	}
	filter := recentGraphFilter(addr, own, since)
	urlStr := "https://graph.microsoft.com/v1.0/me/messages?$top=100&$select=id,conversationId,parentFolderId,receivedDateTime" +
		"&$filter=" + url.QueryEscape(filter)
	members, err := c.fetchConversationPageRecent(ctx, urlStr)
	if err != nil {
		return nil, err
	}
	if len(members) > limit {
		members = newestConversationMessages(members, limit)
	}
	plain := make([]graphConversationMessage, len(members))
	for i, m := range members {
		plain[i] = m.graphConversationMessage
	}
	return c.conversationRefs(ctx, plain)
}

func recentGraphFilter(addr string, own []string, since time.Time) string {
	parts := []string{fmt.Sprintf("from/emailAddress/address eq '%s'", escapeODataString(addr))}
	for _, o := range own {
		if o == "" {
			continue
		}
		parts = append(parts, fmt.Sprintf("(from/emailAddress/address eq '%s' and (contains(toRecipients/emailAddress/address,'%s') or contains(ccRecipients/emailAddress/address,'%s') or contains(bccRecipients/emailAddress/address,'%s')))",
			escapeODataString(o), escapeODataString(addr), escapeODataString(addr), escapeODataString(addr)))
	}
	return "(" + strings.Join(parts, " or ") + ") and receivedDateTime ge " + since.UTC().Format(time.RFC3339)
}

type graphRecentMessage struct {
	graphConversationMessage
	ReceivedDateTime time.Time `json:"receivedDateTime"`
}

// fetchConversationPageRecent walks the $filter's pages for RecentWith.
func (c *client) fetchConversationPageRecent(ctx context.Context, urlStr string) ([]graphRecentMessage, error) {
	return walkConversationPages[graphRecentMessage](ctx, c, urlStr, "listing conversation candidates")
}

// walkConversationPages walks urlStr's @odata.nextLink chain for a
// $filter answer of messages of type T.
func walkConversationPages[T any](ctx context.Context, c *client, urlStr, what string) ([]T, error) {
	var out []T
	for urlStr != "" {
		page, next, err := conversationPageOf[T](ctx, c, urlStr, what)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		urlStr = next
	}
	return out, nil
}

// conversationPageOf is one $filter page.
func conversationPageOf[T any](ctx context.Context, c *client, urlStr, what string) ([]T, string, error) {
	var page struct {
		Value    []T    `json:"value"`
		NextLink string `json:"@odata.nextLink"`
	}
	if err := c.graphGetJSON(ctx, urlStr, what, &page); err != nil {
		return nil, "", err
	}
	return page.Value, page.NextLink, nil
}

func newestConversationMessages(members []graphRecentMessage, limit int) []graphRecentMessage {
	// Insertion keeping newest first; limit is at most the view cap (200)
	// plus any page overshoot, so this stays small.
	out := make([]graphRecentMessage, 0, limit)
	for _, m := range members {
		pos := len(out)
		for i, kept := range out {
			if m.ReceivedDateTime.After(kept.ReceivedDateTime) {
				pos = i
				break
			}
		}
		out = append(out, graphRecentMessage{})
		copy(out[pos+1:], out[pos:])
		out[pos] = m
	}
	return out[:min(limit, len(out))]
}

// fetchConversationPage walks the $filter's pages for the thread.
func (c *client) fetchConversationPage(ctx context.Context, urlStr string) ([]graphConversationMessage, error) {
	return walkConversationPages[graphConversationMessage](ctx, c, urlStr, "listing the conversation")
}

func (c *client) conversationRefs(ctx context.Context, members []graphConversationMessage) ([]cfg_acc.MessageFolderRef, error) {
	if len(members) == 0 {
		return nil, nil
	}
	folderMap, err := c.folderMapContext(ctx)
	if err != nil {
		return nil, err
	}
	refs := make([]cfg_acc.MessageFolderRef, len(members))
	for i, m := range members {
		folder := "Inbox"
		if name, ok := folderMap[m.ParentFolderID]; ok && name != "" {
			folder = name
		}
		refs[i] = cfg_acc.MessageFolderRef{MessageID: email.ID(m.ID), Folder: folder}
	}
	return refs, nil
}

func escapeODataString(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func isGraphNotFound(err error) bool {
	return err != nil && strings.Contains(err.Error(), "status 404")
}

type preferImmutableKey struct{}

// folderMapContext is the folder ID-to-name map, fetched under ctx so a
// cancelled conversation build abandons the walk instead of listing
// every folder first.
func (c *client) folderMapContext(ctx context.Context) (map[string]string, error) {
	if c.immutableIDs {
		ctx = context.WithValue(ctx, preferImmutableKey{}, true)
	}
	_, _, idToName, err := c.fetchFolderTreeContext(ctx, "", "")
	return idToName, err
}

func (c *client) fetchFolderTreeContext(ctx context.Context, parentID, parentPath string) ([]cfg_acc.Item, map[string]string, map[string]string, error) {
	urlStr := "https://graph.microsoft.com/v1.0/me/mailFolders?$top=250"
	if parentID != "" {
		urlStr = fmt.Sprintf("https://graph.microsoft.com/v1.0/me/mailFolders/%s/childFolders?$top=250", url.PathEscape(parentID))
	}
	items := []cfg_acc.Item{}
	idMap := make(map[string]string)
	idToName := make(map[string]string)
	for urlStr != "" {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		folders, nextLink, err := fetchGraphPageContext[graphFolder](ctx, c.client, urlStr, "folders")
		if err != nil {
			return nil, nil, nil, err
		}
		for _, f := range folders {
			fullName := f.DisplayName
			if parentPath != "" {
				fullName = parentPath + "/" + f.DisplayName
			}
			items = append(items, cfg_acc.Item{
				Name:           f.DisplayName,
				FullName:       fullName,
				MessagesTotal:  f.TotalItemCount,
				MessagesUnread: f.UnreadItemCount,
				IsLabel:        true,
			})
			idMap[strings.ToLower(fullName)] = f.ID
			if _, exists := idMap[strings.ToLower(f.DisplayName)]; !exists {
				idMap[strings.ToLower(f.DisplayName)] = f.ID
			}
			idToName[f.ID] = fullName
			if f.ChildFolderCount == 0 {
				continue
			}
			childItems, childMap, childIDToName, err := c.fetchFolderTreeContext(ctx, f.ID, fullName)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("listing the folders in %q: %w", fullName, err)
			}
			items = append(items, childItems...)
			for k, v := range childMap {
				if strings.Contains(k, "/") || idMap[k] == "" {
					idMap[k] = v
				}
			}
			for id, name := range childIDToName {
				idToName[id] = name
			}
		}
		urlStr = nextLink
	}
	return items, idMap, idToName, nil
}
