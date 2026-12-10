package outlook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

type convFakeMsg struct {
	plainID, immID, conv, folderID string
	from, to                       string
	received                       time.Time
}

var convFakeMessages = []convFakeMsg{
	{"m1", "imm-m1", "conv-1", "f-inbox", "alice@example.com", "me@example.com", time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)},
	{"m3", "imm-m3", "conv-1", "f-sent", "me@example.com", "alice@example.com", time.Date(2026, 11, 1, 11, 0, 0, 0, time.UTC)},
	{"m4", "imm-m4", "conv-2", "f-inbox", "alice@example.com", "me@example.com", time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)},
	{"m5", "imm-m5", "conv-3", "f-sent", "me@example.com", "alice@example.com", time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)},
	{"m2", "imm-m2", "conv-4", "f-inbox", "carol@example.com", "me@example.com", time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)},
}

var convFakeFolders = map[string]string{
	"f-inbox": "Inbox", "f-sent": "Sent Items", "f-archive": "Archive",
}

// convTransport answers the conversation endpoints, honouring Prefer
// like Graph does on $filter and on a single get -- and ignoring it on
// $search, which these endpoints never use. It records every Prefer it
// saw, so a test can prove the header was sent.
type convTransport struct {
	immutable bool
	prefers   []string
}

func (t *convTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.prefers = append(t.prefers, req.Header.Get("Prefer"))
	respond := func(status int, v any) (*http.Response, error) {
		b, _ := json.Marshal(v)
		return &http.Response{StatusCode: status, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(string(b))), Request: req}, nil
	}
	p := req.URL.Path
	q := req.URL.Query()
	idFor := func(m convFakeMsg) string {
		if t.immutable {
			return m.immID
		}
		return m.plainID
	}
	switch {
	case strings.HasSuffix(p, "/mailFolders"):
		var value []map[string]any
		for id, name := range convFakeFolders {
			value = append(value, map[string]any{"id": id, "displayName": name})
		}
		return respond(http.StatusOK, map[string]any{"value": value})
	case strings.HasPrefix(p, "/v1.0/me/messages/") && !strings.Contains(p[strings.LastIndex(p, "/")+1:], "$"):
		id := p[strings.LastIndex(p, "/")+1:]
		for _, m := range convFakeMessages {
			if id == m.plainID || id == m.immID {
				return respond(http.StatusOK, map[string]any{
					"id": idFor(m), "conversationId": m.conv, "parentFolderId": m.folderID,
				})
			}
		}
		return respond(http.StatusNotFound, map[string]any{"error": map[string]any{"code": "ErrorItemNotFound"}})
	case strings.HasSuffix(p, "/me/messages"):
		filter := q.Get("$filter")
		var value []map[string]any
		for _, m := range convFakeMessages {
			if convFakeMatches(filter, m) {
				value = append(value, map[string]any{
					"id": idFor(m), "conversationId": m.conv, "parentFolderId": m.folderID,
					"receivedDateTime": m.received.Format(time.RFC3339),
				})
			}
		}
		return respond(http.StatusOK, map[string]any{"value": value})
	}
	return respond(http.StatusNotFound, map[string]any{"error": map[string]any{"code": "NotFound"}})
}

func convFakeMatches(filter string, m convFakeMsg) bool {
	if strings.Contains(filter, "conversationId eq") {
		if open := strings.Index(filter, "'"); open >= 0 {
			conv := filter[open+1:]
			if closeIdx := strings.Index(conv, "'"); closeIdx >= 0 {
				return m.conv == conv[:closeIdx]
			}
		}
		return false
	}
	// RecentWith: from the window and (from addr, or own-to-addr).
	if !strings.Contains(filter, "receivedDateTime ge") {
		return false
	}
	since := filter[strings.Index(filter, "receivedDateTime ge")+len("receivedDateTime ge"):]
	since = strings.TrimSpace(since)
	when, err := time.Parse(time.RFC3339, since)
	if err != nil || m.received.Before(when) {
		return false
	}
	fromAlice := strings.Contains(filter, "from/emailAddress/address eq 'alice@example.com'")
	mineToAlice := strings.Contains(filter, "from/emailAddress/address eq 'me@example.com'") &&
		strings.Contains(filter, "alice@example.com")
	return (fromAlice && strings.EqualFold(m.from, "alice@example.com")) ||
		(mineToAlice && strings.EqualFold(m.from, "me@example.com") && strings.EqualFold(m.to, "alice@example.com"))
}

func convOutlookClient(t *testing.T, immutable bool) (*client, *convTransport) {
	t.Helper()
	tr := &convTransport{immutable: immutable}
	c := &client{
		config:          &cfg_g.Config{},
		account:         cfg_acc.AccountConfig{Name: "test", Type: "outlook"},
		client:          &http.Client{Transport: tr, Timeout: 10 * time.Second},
		immutableIDs:    immutable,
		idsChangeOnMove: !immutable,
		rep:             report.Or(nil),
	}
	return c, tr
}

// $filter honours Prefer: IdType="ImmutableId" -- the candidates come
// back in the cache's scheme with no translation, and the header is on
// the wire. (SearchEmails' $search is the endpoint known not to; see
// translate_ids_test.go.)
func TestConversationCandidatesOutlook_PreferIsHonouredByFilter(t *testing.T) {
	for _, immutable := range []bool{false, true} {
		c, tr := convOutlookClient(t, immutable)
		seed := email.ID("m1")
		if immutable {
			seed = "imm-m1"
		}
		refs, err := c.ConversationCandidates(context.Background(), seed)
		if err != nil {
			t.Fatalf("immutable=%v: %v", immutable, err)
		}
		if len(refs) != 2 {
			t.Fatalf("immutable=%v: refs = %v, want the conversation's two messages", immutable, refs)
		}
		wantIDs := map[string]string{}
		for _, r := range refs {
			wantIDs[string(r.MessageID)] = r.Folder
		}
		id1, id3 := "m1", "m3"
		if immutable {
			id1, id3 = "imm-m1", "imm-m3"
		}
		if wantIDs[id1] != "Inbox" || wantIDs[id3] != "Sent Items" {
			t.Errorf("immutable=%v: refs = %v, want %s Inbox and %s Sent Items in the cache's scheme", immutable, refs, id1, id3)
		}
		sawPrefer := false
		for _, p := range tr.prefers {
			if p == preferImmutableIDs {
				sawPrefer = true
			}
		}
		if immutable && !sawPrefer {
			t.Error("immutable: no request carried Prefer IdType ImmutableId; $filter cannot be trusted to answer in scheme")
		}
		if !immutable {
			for _, p := range tr.prefers {
				if p == preferImmutableIDs {
					t.Error("default IDs: a request carried the immutable Prefer")
				}
			}
		}
	}
}

func TestRecentWithOutlook(t *testing.T) {
	c, _ := convOutlookClient(t, true)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	refs, err := c.RecentWith(context.Background(), "alice@example.com", []string{"me@example.com"}, since, 200)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]string{}
	for _, r := range refs {
		byID[string(r.MessageID)] = r.Folder
	}
	if len(byID) != 4 {
		t.Fatalf("refs = %v, want m1, m4 (from Alice) and m3, m5 (mine to Alice)", refs)
	}
	if byID["imm-m1"] != "Inbox" || byID["imm-m3"] != "Sent Items" {
		t.Errorf("refs = %v, want folders resolved", refs)
	}
	if _, held := byID["imm-m2"]; held {
		t.Errorf("refs = %v, want old Carol mail absent", refs)
	}

	// A gone seed and a cancelled context are errors, not empty answers.
	if _, err := c.ConversationCandidates(context.Background(), "absent"); !errors.Is(err, mailclient.ErrMessageGone) {
		t.Errorf("absent err = %v, want ErrMessageGone", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.ConversationCandidates(ctx, "imm-m1"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled err = %v, want context.Canceled", err)
	}
	_ = fmt.Sprint()
}
