package jmap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"git.sr.ht/~rockorager/go-jmap/mail/emailsubmission"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	mailemail "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
)

// fakeJMAP is a small stateful JMAP server behind an http.RoundTripper, so a
// fault test can tell what the server actually did from what the client
// reported: a mutation the client calls failed may still have landed.
type fakeJMAP struct {
	mu        sync.Mutex
	raw       map[string][]byte // email ID -> message bytes
	updated   map[string]int    // email ID -> Email/set updates applied
	destroyed map[string]int    // email ID -> Email/set destroys applied
	uploads   int
	imports   int
	// methodError, when set, answers every Email/set with a method-level
	// error of that type instead of a SetResponse.
	methodError string
	// queryError, when set, answers every Email/query with a method-level
	// error of that type.
	queryError string
	// submitError, when set, answers EmailSubmission/set with a method-level
	// error of that type.
	submitError string
	submissions int
	// patches records the last Email/set patch per ID, as raw values, so
	// a test can see which keyword a mutator set.
	patches map[string]map[string]json.RawMessage
	// refuseUpdate names IDs an Email/set update refuses, answered in
	// notUpdated as a real server refuses one message of a batch.
	refuseUpdate map[string]bool
	// threads maps a thread ID to its member email IDs, and emailThread
	// an email ID to its thread -- what a real server maintains for
	// Thread/get and Email/get's threadId. Empty means no threading:
	// every email answers its own thread.
	threads     map[string][]string
	emailThread map[string]string
	// mailboxes maps an email ID to its mailbox IDs ("mb-inbox" as
	// faultedClient names them); an email absent here answers Inbox.
	mailboxes map[string][]string
	// received maps an email ID to its receivedAt; absent answers a
	// fixed 2026 date.
	received map[string]time.Time
	// threadError, when set, answers every Thread/get with a
	// method-level error of that type.
	threadError string
}

func newFakeJMAP() *fakeJMAP {
	return &fakeJMAP{
		raw: map[string][]byte{
			"m1": []byte("From: a@example.com\r\nTo: b@example.com\r\nSubject: one\r\nMessage-ID: <m1@example.com>\r\nDate: Mon, 2 Mar 2026 10:00:00 +0000\r\n\r\nThe first body, long enough to be cut in half.\r\n"),
			"m2": []byte("From: c@example.com\r\nTo: b@example.com\r\nSubject: two\r\nMessage-ID: <m2@example.com>\r\nDate: Tue, 3 Mar 2026 10:00:00 +0000\r\n\r\nThe second body.\r\n"),
		},
		updated:   map[string]int{},
		destroyed: map[string]int{},
	}
}

func (f *fakeJMAP) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body := []byte{}
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
	}
	switch {
	case strings.HasPrefix(req.URL.Path, "/download/"):
		raw, ok := f.raw[strings.TrimPrefix(strings.TrimPrefix(req.URL.Path, "/download/"), "blob-")]
		if !ok {
			return fakeReply(req, http.StatusNotFound, "not found"), nil
		}
		return fakeReply(req, http.StatusOK, string(raw)), nil
	case strings.HasPrefix(req.URL.Path, "/upload/"):
		f.uploads++
		return fakeReply(req, http.StatusOK, fmt.Sprintf(`{"accountId":"acc-1","blobId":"blob-up-%d","type":"message/rfc822","size":%d}`, f.uploads, len(body))), nil
	}
	return f.api(req, body)
}

// api answers a JMAP API request, one response per method call.
func (f *fakeJMAP) api(req *http.Request, body []byte) (*http.Response, error) {
	var in struct {
		MethodCalls [][3]json.RawMessage `json:"methodCalls"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return fakeReply(req, http.StatusBadRequest, "bad request"), nil
	}
	var out []string
	for _, call := range in.MethodCalls {
		var name string
		_ = json.Unmarshal(call[0], &name)
		name, args := f.answer(name, call[1])
		out = append(out, fmt.Sprintf(`[%q,%s,%s]`, name, args, call[2]))
	}
	return fakeReply(req, http.StatusOK, `{"sessionState":"s","methodResponses":[`+strings.Join(out, ",")+`]}`), nil
}

// answer applies one method call and returns the response's name and args.
func (f *fakeJMAP) answer(name string, raw json.RawMessage) (string, string) {
	var args struct {
		IDs      []string                   `json:"ids"`
		Update   map[string]json.RawMessage `json:"update"`
		Destroy  []string                   `json:"destroy"`
		Create   map[string]json.RawMessage `json:"create"`
		Filter   map[string]json.RawMessage `json:"filter"`
		Limit    int                        `json:"limit"`
		Position int                        `json:"position"`
	}
	_ = json.Unmarshal(raw, &args)
	switch name {
	case "Email/get":
		var list []string
		for _, id := range args.IDs {
			if _, ok := f.raw[id]; ok {
				list = append(list, f.emailJSON(id))
			}
		}
		return name, `{"accountId":"acc-1","state":"s","list":[` + strings.Join(list, ",") + `],"notFound":[]}`
	case "Thread/get":
		if f.threadError != "" {
			return "error", fmt.Sprintf(`{"type":%q}`, f.threadError)
		}
		var list []string
		for _, id := range args.IDs {
			members := f.threads[id]
			quoted := make([]string, len(members))
			for i, m := range members {
				quoted[i] = fmt.Sprintf("%q", m)
			}
			list = append(list, fmt.Sprintf(`{"id":%q,"emailIds":[%s]}`, id, strings.Join(quoted, ",")))
		}
		return name, `{"accountId":"acc-1","state":"s","list":[` + strings.Join(list, ",") + `],"notFound":[]}`
	case "Email/query":
		if f.queryError != "" {
			return "error", fmt.Sprintf(`{"type":%q}`, f.queryError)
		}
		ids := f.queryIDs(args.Filter, args.Limit, args.Position)
		quoted := make([]string, len(ids))
		for i, id := range ids {
			quoted[i] = fmt.Sprintf("%q", id)
		}
		return name, `{"accountId":"acc-1","queryState":"q","ids":[` + strings.Join(quoted, ",") + `],"position":0}`
	case "Email/import":
		f.imports++
		return name, fmt.Sprintf(`{"accountId":"acc-1","created":{"import1":{"id":"imported-%d"}}}`, f.imports)
	case "Email/set":
		if len(args.Create) > 0 && f.methodError == "" {
			var made []string
			for key := range args.Create {
				made = append(made, fmt.Sprintf(`%q:{"id":"made-%s"}`, key, key))
			}
			return name, `{"accountId":"acc-1","created":{` + strings.Join(made, ",") + `}}`
		}
		return f.applySet(name, args.Update, args.Destroy)
	case "EmailSubmission/set":
		if f.submitError != "" {
			return "error", fmt.Sprintf(`{"type":%q}`, f.submitError)
		}
		f.submissions++
		return name, `{"accountId":"acc-1","created":{"sub1":{"id":"s1"}}}`
	}
	return "error", `{"type":"unknownMethod"}`
}

func (f *fakeJMAP) applySet(name string, update map[string]json.RawMessage, destroy []string) (string, string) {
	if f.methodError != "" {
		return "error", fmt.Sprintf(`{"type":%q}`, f.methodError)
	}
	updated := map[string]any{}
	notUpdated := map[string]any{}
	if f.patches == nil {
		f.patches = map[string]map[string]json.RawMessage{}
	}
	for id, patch := range update {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(patch, &fields)
		f.patches[id] = fields
		if f.refuseUpdate[id] {
			notUpdated[id] = map[string]any{"type": "invalidProperties", "description": "refused"}
			continue
		}
		f.updated[id]++
		updated[id] = nil
	}
	for _, id := range destroy {
		f.destroyed[id]++
	}
	u, _ := json.Marshal(updated)
	d, _ := json.Marshal(destroy)
	nu, _ := json.Marshal(notUpdated)
	return name, fmt.Sprintf(`{"accountId":"acc-1","updated":%s,"destroyed":%s,"notUpdated":%s}`, u, d, nu)
}

// appliedTo reports whether every ID was updated (or, for destroy, destroyed).
func (f *fakeJMAP) appliedTo(ids []mailemail.ID, destroy bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		n := f.updated[string(id)]
		if destroy {
			n = f.destroyed[string(id)]
		}
		if n == 0 {
			return false
		}
	}
	return true
}

func (f *fakeJMAP) importCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.imports
}

// emailJSON is one Email/get list entry: blob, thread, mailboxes and
// arrival time as a real server answers them.
func (f *fakeJMAP) emailJSON(id string) string {
	threadID := f.emailThread[id]
	mailboxes := f.mailboxes[id]
	if len(mailboxes) == 0 {
		mailboxes = []string{"mb-inbox"}
	}
	mbQuoted := make([]string, len(mailboxes))
	for i, mb := range mailboxes {
		mbQuoted[i] = fmt.Sprintf("%q:true", mb)
	}
	received := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	if t, ok := f.received[id]; ok {
		received = t
	}
	return fmt.Sprintf(`{"id":%q,"blobId":"blob-%s","threadId":%q,"mailboxIds":{%s},"receivedAt":%q,"keywords":{}}`,
		id, id, threadID, strings.Join(mbQuoted, ","), received.Format(time.RFC3339))
}

// queryIDs answers Email/query: when the fake holds no thread/mailbox
// state it is the canned pair, as before; otherwise the filter's
// from/to/cc/bcc/after fields are applied over the seeded messages'
// headers and arrival times, newest first, paged by position/limit.
func (f *fakeJMAP) queryIDs(filter map[string]json.RawMessage, limit, position int) []string {
	if f.emailThread == nil && f.mailboxes == nil && f.received == nil {
		return []string{"m1", "m2"}
	}
	field := func(name string) string {
		var s string
		_ = json.Unmarshal(filter[name], &s)
		return s
	}
	var after time.Time
	if raw, ok := filter["after"]; ok {
		_ = json.Unmarshal(raw, &after)
	}
	ids := make([]string, 0, len(f.raw))
	for id := range f.raw {
		ids = append(ids, id)
	}
	matched := ids[:0]
	for _, id := range ids {
		// ids is being filtered in place; copy before reuse is unneeded
		// because matched writes at or behind the range index.
		if f.matchesFilter(id, field("from"), field("to"), field("cc"), field("bcc"), after) {
			matched = append(matched, id)
		}
	}
	// Newest first by arrival time, ID as the tiebreak.
	rec := func(id string) time.Time {
		if t, ok := f.received[id]; ok {
			return t
		}
		return time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	}
	for i := 1; i < len(matched); i++ {
		for j := i; j > 0; j-- {
			a, b := matched[j-1], matched[j]
			if rec(b).After(rec(a)) || (rec(b).Equal(rec(a)) && b < a) {
				matched[j-1], matched[j] = b, a
			} else {
				break
			}
		}
	}
	if position > 0 {
		if position >= len(matched) {
			return nil
		}
		matched = matched[position:]
	}
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	return matched
}

func (f *fakeJMAP) matchesFilter(id, from, to, cc, bcc string, after time.Time) bool {
	if !after.IsZero() {
		received := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
		if t, ok := f.received[id]; ok {
			received = t
		}
		if !received.After(after) {
			return false
		}
	}
	headers := map[string]string{}
	for _, line := range strings.Split(string(f.raw[id]), "\n") {
		if line == "" {
			break
		}
		name, value, _ := strings.Cut(line, ":")
		headers[strings.ToLower(strings.TrimSpace(name))] = strings.TrimSpace(value)
	}
	has := func(hdr, want string) bool {
		return want == "" || strings.Contains(strings.ToLower(headers[hdr]), strings.ToLower(want))
	}
	return has("from", from) && has("to", to) && has("cc", cc) && has("bcc", bcc)
}

func fakeReply(req *http.Request, code int, body string) *http.Response {
	h := make(http.Header)
	h.Set("Content-Type", "application/json")
	if strings.HasPrefix(req.URL.Path, "/download/") {
		h.Set("Content-Type", "message/rfc822")
	}
	return &http.Response{StatusCode: code, Status: http.StatusText(code), Header: h,
		Body: io.NopCloser(strings.NewReader(body)), Request: req}
}

// callsMethod picks a JMAP API request that invokes method, reading the body
// through GetBody so the request still carries it to the server.
func callsMethod(method string) func(*http.Request) bool {
	return func(req *http.Request) bool {
		if req.GetBody == nil || req.URL.Path != "/api" {
			return false
		}
		rc, err := req.GetBody()
		if err != nil {
			return false
		}
		defer rc.Close()
		b, _ := io.ReadAll(rc)
		return bytes.Contains(b, []byte(`"`+method+`"`))
	}
}

// hitsPath picks a request to the download or upload endpoint.
func hitsPath(prefix string) func(*http.Request) bool {
	return func(req *http.Request) bool { return strings.HasPrefix(req.URL.Path, prefix) }
}

// faultedClient builds a client whose mailboxes are already known (so no
// Mailbox/get joins the counts), whose cache is a fresh directory, and whose
// requests pass through ft to server. timeout bounds each request, as init's
// 60s client timeout does in production; the methods without a context rely
// on it to end a stalled request.
func faultedClient(t *testing.T, server *fakeJMAP, ft *backendtest.FaultTransport, timeout time.Duration) *client {
	t.Helper()
	ft.Next = server
	sess := newTestMailSession("https://test.local/api")
	sess.DownloadURL = "https://test.local/download/{blobId}"
	sess.UploadURL = "https://test.local/upload/{accountId}"
	sess.RawCapabilities[emailsubmission.URI] = []byte("{}")
	return &client{
		config:    &cfg_g.Config{AccountCache: cachedir.At(t.TempDir()), Policy: cfg_g.Policy{Limit: 10}},
		account:   cfg_acc.AccountConfig{Name: "test"},
		accID:     "acc-1",
		mailboxID: map[string]jmap.ID{"Inbox": "mb-inbox", "Archive": "mb-archive", "Spam": "mb-spam"},
		client: &jmap.Client{
			SessionEndpoint: "https://test.local/session",
			Session:         sess,
			HttpClient:      &http.Client{Transport: problemTransport{next: ft}, Timeout: timeout},
		},
		rep: report.Or(nil),
	}
}

// noRetryDelay makes every retry immediate for the test's duration.
func noRetryDelay(t *testing.T) {
	t.Helper()
	jmapBase, blobBase := jmapRetryBaseDelay, blobRetryBaseDelay
	jmapRetryBaseDelay, blobRetryBaseDelay = 0, 0
	t.Cleanup(func() { jmapRetryBaseDelay, blobRetryBaseDelay = jmapBase, blobBase })
}
