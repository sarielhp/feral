package gmail

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/api/option"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
	gmailapi "google.golang.org/api/gmail/v1"
)

// convGmailState is what the fake Gmail holds: messages with a thread
// each, labels, arrival epochs, subjects, and from/to for the query fake.
type convMsg struct {
	id, thread string
	labels     []string
	from, to   string
	subject    string
	received   int64
}

var convMessages = map[string]convMsg{
	"m1": {id: "m1", thread: "t1", labels: []string{"INBOX"}, from: "alice@example.com", to: "me@example.com", received: 1794000000},
	"m3": {id: "m3", thread: "t1", labels: []string{"SENT"}, from: "me@example.com", to: "alice@example.com", received: 1794003600},
	"m4": {id: "m4", thread: "t2", labels: []string{"INBOX"}, from: "alice@example.com", to: "me@example.com", received: 1794007200},
	"m5": {id: "m5", thread: "t3", labels: []string{"SENT"}, from: "me@example.com", to: "alice@example.com", received: 1794010800},
	"m2": {id: "m2", thread: "t4", labels: []string{"INBOX"}, from: "carol@example.com", to: "me@example.com", received: 1793900000},
}

func convHandler() http.Handler {
	return convHandlerFor(convMessages)
}

func convHandlerFor(msgs map[string]convMsg) http.Handler {
	labels := map[string]string{
		"INBOX": "INBOX", "SENT": "SENT", "Label_9": "Archive",
	}
	_ = labels
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/labels"):
			_, _ = w.Write([]byte(`{"labels":[{"id":"Label_9","name":"Archive"}]}`))
		case strings.Contains(p, "/users/me/threads/"):
			threadID := p[strings.LastIndex(p, "/")+1:]
			var members []map[string]any
			for _, m := range msgs {
				if m.thread == threadID {
					members = append(members, map[string]any{"id": m.id, "threadId": m.thread, "labelIds": m.labels})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": threadID, "messages": members})
		case strings.Contains(p, "/users/me/messages/"):
			id := p[strings.LastIndex(p, "/")+1:]
			m, ok := msgs[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"code":404,"message":"not found"}}`))
				return
			}
			resp := map[string]any{"id": m.id, "threadId": m.thread, "labelIds": m.labels, "internalDate": strconv.FormatInt(m.received*1000, 10)}
			if m.subject != "" {
				resp["payload"] = map[string]any{"headers": []map[string]string{{"name": "Subject", "value": m.subject}}}
			}
			_ = json.NewEncoder(w).Encode(resp)
		case strings.HasSuffix(p, "/messages"):
			q := r.URL.Query().Get("q")
			after := int64(0)
			for _, part := range strings.Fields(q) {
				if strings.HasPrefix(part, "after:") {
					var v int64
					_, _ = fmtSscanf(part[len("after:"):], &v)
					after = v
				}
			}
			var fromQ, toQ string
			for _, part := range strings.Fields(q) {
				if strings.HasPrefix(part, "from:") {
					fromQ = part[len("from:"):]
				}
				if strings.HasPrefix(part, "to:") {
					toQ = part[len("to:"):]
				}
			}
			subjectQ := ""
			if i := strings.Index(q, "subject:"); i >= 0 {
				rest := strings.TrimSpace(q[i+len("subject:"):])
				if strings.HasPrefix(rest, `"`) {
					rest = rest[1:]
					if j := strings.Index(rest, `"`); j >= 0 {
						rest = rest[:j]
					}
				} else if j := strings.Index(rest, " "); j >= 0 {
					rest = rest[:j]
				}
				subjectQ = strings.ToLower(rest)
			}
			var list []map[string]string
			for id, m := range msgs {
				if after > 0 && m.received <= after {
					continue
				}
				if fromQ != "" && !strings.Contains(strings.ToLower(m.from), strings.ToLower(fromQ)) {
					continue
				}
				if toQ != "" && !strings.Contains(strings.ToLower(m.to), strings.ToLower(toQ)) {
					continue
				}
				if subjectQ != "" && !strings.Contains(strings.ToLower(m.subject), subjectQ) {
					continue
				}
				list = append(list, map[string]string{"id": id, "threadId": m.thread})
			}
			if list == nil {
				list = []map[string]string{}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"messages": list})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func fmtSscanf(s string, v *int64) (int, error) {
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int64(c-'0')
	}
	*v = n
	return 1, nil
}

func convClient(t *testing.T, ft *backendtest.FaultTransport) *client {
	t.Helper()
	return convClientFor(t, ft, convHandler())
}

func convClientFor(t *testing.T, ft *backendtest.FaultTransport, handler http.Handler) *client {
	t.Helper()
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	if ft == nil {
		ft = &backendtest.FaultTransport{}
	}
	ft.Next = ts.Client().Transport
	hc := &http.Client{Transport: ft, Timeout: 10 * time.Second}
	srv, err := gmailapi.NewService(context.Background(), option.WithHTTPClient(hc), option.WithEndpoint(ts.URL+"/"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{AccountCache: cachedir.At(t.TempDir())}
	return &client{
		config:  cfg,
		account: cfg_acc.AccountConfig{Name: "test"},
		rep:     report.Or(nil),
		srv:     srv,
	}
}

func TestConversationCandidatesGmail(t *testing.T) {
	c := convClient(t, nil)
	refs, err := c.ConversationCandidates(context.Background(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 {
		t.Fatalf("refs = %v, want the thread's two messages", refs)
	}
	byID := map[string]string{}
	for _, r := range refs {
		byID[string(r.MessageID)] = r.Folder
	}
	if byID["m1"] != "INBOX" || byID["m3"] != "SENT" {
		t.Errorf("refs = %v, want m1 INBOX and m3 SENT", refs)
	}
	if _, err := c.ConversationCandidates(context.Background(), "absent"); !errors.Is(err, mailclient.ErrMessageGone) {
		t.Errorf("absent err = %v, want ErrMessageGone", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.ConversationCandidates(ctx, "m1"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled err = %v, want context.Canceled", err)
	}
}

// Gmail can split one header thread into two of its own threads (a
// reply sent as a new message starts a new Gmail thread, and the
// replies to it join that one), so threads.get alone returns only
// one segment. Candidates must bridge the split -- here by the
// shared subject -- from a seed in either segment, or the segment
// the seed does not sit in is dropped whenever the cache does not
// already hold it. s5 shares the subject but belongs to neither
// segment: it may ride along as a candidate, since the caller
// decides membership by the header rule.
func TestConversationCandidatesGmailSplitThread(t *testing.T) {
	const core = "feral split thread canary"
	msgs := map[string]convMsg{
		"s1": {id: "s1", thread: "tA", labels: []string{"SENT"}, subject: core, from: "me@example.com", received: 1794000000},
		"s2": {id: "s2", thread: "tA", labels: []string{"INBOX"}, subject: "Re: " + core, from: "alice@example.com", received: 1794000600},
		"s3": {id: "s3", thread: "tB", labels: []string{"SENT"}, subject: "Re: " + core, from: "me@example.com", received: 1794001200},
		"s4": {id: "s4", thread: "tB", labels: []string{"INBOX"}, subject: "Re: " + core, from: "alice@example.com", received: 1794001800},
		"s5": {id: "s5", thread: "tC", labels: []string{"INBOX"}, subject: core, from: "carol@example.com", received: 1794002400},
	}
	c := convClientFor(t, nil, convHandlerFor(msgs))
	for _, seed := range []email.ID{"s2", "s4"} {
		refs, err := c.ConversationCandidates(context.Background(), seed)
		if err != nil {
			t.Fatalf("candidates of %s: %v", seed, err)
		}
		byID := map[string]string{}
		for _, r := range refs {
			byID[string(r.MessageID)] = r.Folder
		}
		want := map[string]string{"s1": "SENT", "s2": "INBOX", "s3": "SENT", "s4": "INBOX"}
		for id, folder := range want {
			if byID[id] != folder {
				t.Errorf("candidates of %s: %s = %q, want %q (refs %v)", seed, id, byID[id], folder, refs)
			}
		}
	}
}

func TestRecentWithGmail(t *testing.T) {
	c := convClient(t, nil)
	since := time.Unix(1793990000, 0)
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
	if byID["m1"] != "INBOX" || byID["m3"] != "SENT" {
		t.Errorf("refs = %v, want m1 INBOX and m3 SENT", refs)
	}
	if _, held := byID["m2"]; held {
		t.Errorf("refs = %v, want m2 (Carol, before the window) absent", refs)
	}
	_ = email.ID("")
}
