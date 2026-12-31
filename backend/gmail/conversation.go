package gmail

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"

	gmailapi "google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"
)

// ConversationCandidates is the server's thread of id: messages.get
// (minimal) for its threadId, threads.get (metadata) for the members
// and their labels, plus every message carrying the seed's subject
// (Re:/Fwd: prefixes stripped) that threads.get did not return.
// Candidates only -- Gmail groups unrelated mail by subject into one
// thread, so the caller decides membership by the header rule. No
// body is downloaded here, so a failure caches nothing.
//
// The subject search is not decoration: Gmail also splits one
// header thread into two of its own threads -- a reply sent as a new
// message starts a new Gmail thread and the replies to it join that
// one -- so threads.get of the seed returns only the segment the
// seed sits in (checked live: a six-message thread came back as
// {root, first reply} from a seed in the first segment and as the
// other four from a seed in the second). The other segment is then
// no candidate at all, and the header closure can only return it
// from a cache that already holds it. The shared subject is the
// bridge both ways: every segment member carries it, strangers who
// share it ride along as candidates and are filtered by the caller.
func (c *client) ConversationCandidates(ctx context.Context, id email.ID) ([]cfg_acc.MessageFolderRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	srv, err := c.service(ctx)
	if err != nil {
		return nil, err
	}
	meta, err := srv.Users.Messages.Get("me", string(id)).Format("minimal").Fields("id,threadId,labelIds").Context(ctx).Do()
	if err != nil {
		if isNotFound(err) {
			return nil, fmt.Errorf("%w: %s", mailclient.ErrMessageGone, id)
		}
		return nil, fmt.Errorf("conversation candidates for %s: %w", id, err)
	}
	if meta.ThreadId == "" {
		return nil, fmt.Errorf("%w: %s has no thread", mailclient.ErrMessageGone, id)
	}
	thread, err := srv.Users.Threads.Get("me", meta.ThreadId).Format("metadata").Fields("id,messages/id,messages/labelIds").Context(ctx).Do()
	if err != nil {
		if isNotFound(err) {
			return nil, fmt.Errorf("%w: thread %s", mailclient.ErrMessageGone, meta.ThreadId)
		}
		return nil, fmt.Errorf("get thread %s: %w", meta.ThreadId, err)
	}
	idToName, err := fetchAccountLabelMappingContext(ctx, srv)
	if err != nil {
		return nil, err
	}
	refs := make([]cfg_acc.MessageFolderRef, 0, len(thread.Messages))
	for _, m := range thread.Messages {
		refs = append(refs, cfg_acc.MessageFolderRef{
			MessageID: email.ID(m.Id),
			Folder:    resolveFolderFromLabels(m.LabelIds, idToName),
		})
	}
	return appendSubjectCandidates(ctx, srv, id, refs, idToName)
}

// conversationSubjectLimit bounds the subject search: a subject
// shared by more mail than this returns its newest matches, which
// is the same bound the conversation view itself keeps.
const conversationSubjectLimit = 200

// appendSubjectCandidates adds, after the thread's own refs, every
// message whose subject is the seed's subject with its Re:/Fwd:
// prefixes stripped and that the thread did not already name --
// the other segment of a thread Gmail split in two (see
// ConversationCandidates). A seed with no subject to search by
// adds nothing.
func appendSubjectCandidates(ctx context.Context, srv *gmailapi.Service, id email.ID, refs []cfg_acc.MessageFolderRef, idToName map[string]string) ([]cfg_acc.MessageFolderRef, error) {
	subject, err := seedSubject(ctx, srv, id)
	if err != nil {
		return nil, err
	}
	core := strings.Join(strings.Fields(email.StripSubjectPrefix(subject)), " ")
	core = strings.ReplaceAll(core, `"`, "")
	if core == "" {
		return refs, nil
	}
	ids, err := searchMessageIDsContext(ctx, srv, `subject:"`+core+`"`, conversationSubjectLimit)
	if err != nil {
		return nil, err
	}
	seen := make(map[email.ID]bool, len(refs))
	for _, ref := range refs {
		seen[ref.MessageID] = true
	}
	for _, mid := range ids {
		if seen[mid] {
			continue
		}
		seen[mid] = true
		folder, err := messageFolderContext(ctx, srv, mid, idToName)
		if err != nil {
			return nil, err
		}
		refs = append(refs, cfg_acc.MessageFolderRef{MessageID: mid, Folder: folder})
	}
	return refs, nil
}

// seedSubject is id's Subject header, decoded as a summary's subject
// is, or "" when it carries none.
func seedSubject(ctx context.Context, srv *gmailapi.Service, id email.ID) (string, error) {
	meta, err := srv.Users.Messages.Get("me", string(id)).Format("metadata").MetadataHeaders("Subject").Fields("payload/headers").Context(ctx).Do()
	if err != nil {
		if isNotFound(err) {
			return "", fmt.Errorf("%w: %s", mailclient.ErrMessageGone, id)
		}
		return "", fmt.Errorf("conversation subject of %s: %w", id, err)
	}
	if meta.Payload == nil {
		return "", nil
	}
	for _, h := range meta.Payload.Headers {
		if strings.EqualFold(h.Name, "Subject") {
			return email.DecodeHeader(nil, h.Value), nil
		}
	}
	return "", nil
}

func isNotFound(err error) bool {
	var gerr *googleapi.Error
	return errors.As(err, &gerr) && gerr.Code == 404
}

// RecentWith is two Gmail queries over the window: from addr since the
// window, and from any own address to addr, each with its folder
// resolved from the message's labels. Gmail's after: is epoch seconds
// and its dates are arrival times, so a message the caller then
// re-checks by its Date header can only be filtered tighter, never
// looser, by asking from the window's start.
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
	srv, err := c.service(ctx)
	if err != nil {
		return nil, err
	}
	queries := recentGmailQueries(addr, own, since.Unix())
	seen := make(map[email.ID]bool)
	var ids []email.ID
	// Every query runs, each bounded by limit: stopping at the first
	// query that fills the limit would let the from-addr hits starve
	// the owner's own replies out of the merged set entirely.
	for _, q := range queries {
		page, searchErr := searchMessageIDsContext(ctx, srv, q, limit)
		if searchErr != nil {
			return nil, fmt.Errorf("recent with %s: %w", addr, searchErr)
		}
		for _, id := range page {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	idToName, err := fetchAccountLabelMappingContext(ctx, srv)
	if err != nil {
		return nil, err
	}
	return recentGmailRefs(ctx, srv, ids, idToName, limit)
}

// recentGmailRefs resolves ids to folder refs, ranks them newest
// first by their internal dates, and only then applies the limit, so
// the newest messages overall survive from whichever query found them.
func recentGmailRefs(ctx context.Context, srv *gmailapi.Service, ids []email.ID, idToName map[string]string, limit int) ([]cfg_acc.MessageFolderRef, error) {
	type candidate struct {
		ref      cfg_acc.MessageFolderRef
		internal int64
	}
	candidates := make([]candidate, 0, len(ids))
	for _, id := range ids {
		ref, internal, err := messageRefContext(ctx, srv, id, idToName)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate{ref: ref, internal: internal})
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if a.internal != b.internal {
			if a.internal > b.internal {
				return -1
			}
			return 1
		}
		return strings.Compare(string(a.ref.MessageID), string(b.ref.MessageID))
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	refs := make([]cfg_acc.MessageFolderRef, len(candidates))
	for i, c := range candidates {
		refs[i] = c.ref
	}
	return refs, nil
}

func recentGmailQueries(addr string, own []string, after int64) []string {
	queries := []string{fmt.Sprintf("from:%s after:%d", addr, after)}
	for _, o := range own {
		if o == "" {
			continue
		}
		queries = append(queries, fmt.Sprintf("from:%s to:%s after:%d", o, addr, after))
	}
	return queries
}

// resolveFolderFromLabels is the folder a message with these labels is shown
// in: the trash or spam when it is there, since such a message keeps its other
// labels -- a draft thrown away was listed in Drafts -- else the first label
// that is not a system one, else the first candidate, else INBOX.
func resolveFolderFromLabels(labelIDs []string, idToName map[string]string) string {
	for _, out := range []string{"TRASH", "SPAM"} {
		if slices.Contains(labelIDs, out) {
			return out
		}
	}
	var candidates []string
	for _, lid := range labelIDs {
		name := idToName[lid]
		if name == "" {
			name = lid
		}
		if ignoredGmailLabels[name] || strings.HasPrefix(name, "CATEGORY_") {
			continue
		}
		candidates = append(candidates, name)
	}
	for _, name := range candidates {
		if !gmailSystemLabels[name] {
			return name
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return "INBOX"
}

func fetchAccountLabelMappingContext(ctx context.Context, srv *gmailapi.Service) (map[string]string, error) {
	labelsRes, err := srv.Users.Labels.List("me").Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("list labels: %w", err)
	}
	idToName := make(map[string]string, len(labelsRes.Labels))
	for _, l := range labelsRes.Labels {
		idToName[l.Id] = l.Name
	}
	return idToName, nil
}

func messageFolderContext(ctx context.Context, srv *gmailapi.Service, id email.ID, idToName map[string]string) (string, error) {
	ref, _, err := messageRefContext(ctx, srv, id, idToName)
	return ref.Folder, err
}

// messageRefContext is one message's folder ref and its internal
// date (epoch milliseconds), from one minimal get.
func messageRefContext(ctx context.Context, srv *gmailapi.Service, id email.ID, idToName map[string]string) (cfg_acc.MessageFolderRef, int64, error) {
	meta, err := srv.Users.Messages.Get("me", string(id)).Format("minimal").Fields("id,labelIds,internalDate").Context(ctx).Do()
	if err != nil {
		return cfg_acc.MessageFolderRef{}, 0, fmt.Errorf("resolve folder of %s: %w", id, err)
	}
	ref := cfg_acc.MessageFolderRef{MessageID: id, Folder: resolveFolderFromLabels(meta.LabelIds, idToName)}
	return ref, meta.InternalDate, nil
}

func searchMessageIDsContext(ctx context.Context, srv *gmailapi.Service, query string, limit int) ([]email.ID, error) {
	var ids []email.ID
	pageToken := ""
	for {
		call := srv.Users.Messages.List("me").Q(query).IncludeSpamTrash(true).Fields("messages/id,nextPageToken")
		call = call.MaxResults(int64(searchPageSize(limit, len(ids))))
		if pageToken != "" {
			call = call.PageToken(pageToken)
		}
		res, err := call.Context(ctx).Do()
		if err != nil {
			return nil, fmt.Errorf("gmail search %q: %w", query, err)
		}
		for _, m := range res.Messages {
			ids = append(ids, email.ID(m.Id))
		}
		if res.NextPageToken == "" {
			break
		}
		if limit > 0 && len(ids) >= limit {
			break
		}
		pageToken = res.NextPageToken
	}
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	return ids, nil
}
