package outlook

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"
)

// fakeMIME is what Graph's $value serves: a message, starting with its headers.
const fakeMIME = "Received: from mx.example.invalid\r\nSubject: fault test\r\nDate: Mon, 23 Nov 2026 10:00:00 +0000\r\n\r\nbody of the message\r\n"

// faultTestTimeout stands in for the 30s Timeout getOutlookClient sets: the
// mutators take no context, so that Timeout is all that ends a stalled one.
const faultTestTimeout = 500 * time.Millisecond

// fakeGraph answers each request the mutators, the sync and the download make
// as Graph does when nothing goes wrong.
func fakeGraph(req *http.Request) *http.Response {
	p := req.URL.Path
	isGet := req.Method == http.MethodGet
	switch {
	case isGet && strings.HasSuffix(p, "/$value"):
		resp := statusResponse(http.StatusOK, "", fakeMIME)
		resp.Header.Set("Content-Type", "text/plain")
		return resp
	case isGet && strings.HasSuffix(p, "/messages"):
		return statusResponse(http.StatusOK, "", `{"value":[{"id":"m1","isRead":false}]}`)
	case isGet && strings.HasSuffix(p, "/childFolders"):
		return statusResponse(http.StatusOK, "", `{"value":[]}`)
	case isGet && strings.HasSuffix(p, "/mailFolders"):
		return statusResponse(http.StatusOK, "", `{"value":[{"id":"f-inbox","displayName":"Inbox"},`+
			`{"id":"f-archive","displayName":"Archive"},{"id":"f-junk","displayName":"Junk Email"}]}`)
	case isGet && strings.HasSuffix(p, "/mailFolders/junkemail"):
		return statusResponse(http.StatusOK, "", `{"id":"f-junk","displayName":"Junk Email"}`)
	case strings.HasSuffix(p, "/move"), strings.HasSuffix(p, "/copy"):
		return statusResponse(http.StatusCreated, "", `{"id":"new-m1"}`)
	case strings.HasSuffix(p, "/permanentDelete"):
		return statusResponse(http.StatusNoContent, "", "")
	case strings.HasSuffix(p, "/sendMail"):
		return statusResponse(http.StatusAccepted, "", "")
	case req.Method == http.MethodPatch:
		return statusResponse(http.StatusOK, "", `{"id":"m1","isRead":true}`)
	case req.Method == http.MethodPost && strings.HasSuffix(p, "/me/messages"):
		return statusResponse(http.StatusCreated, "", `{"id":"draft-1"}`)
	case req.Method == http.MethodPost && strings.HasSuffix(p, "/mailFolders"):
		return statusResponse(http.StatusCreated, "", `{"id":"f-new","displayName":"New"}`)
	}
	return statusResponse(http.StatusNotFound, "", `{"error":{"code":"NotFound"}}`)
}

// wireLog counts every request that left the client, faulted or not, so a
// test can tell a create sent twice from one sent once.
type wireLog struct {
	next http.RoundTripper
	mu   sync.Mutex
	sent map[string]int
}

func (w *wireLog) RoundTrip(req *http.Request) (*http.Response, error) {
	w.mu.Lock()
	w.sent[req.Method+" "+req.URL.Path]++
	w.mu.Unlock()
	return w.next.RoundTrip(req)
}

// creates are the requests that make something new on the server. After an
// ambiguous failure the server may have acted, so none may be sent twice.
var creates = []string{
	"POST /v1.0/me/messages", "POST /v1.0/me/sendMail",
	"POST /v1.0/me/mailFolders", "POST /v1.0/me/messages/m1/copy",
}

func (w *wireLog) assertNoCreateResent(t *testing.T, throttledRetry bool) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, k := range creates {
		limit := 1
		if throttledRetry && strings.HasSuffix(k, "/copy") {
			limit = graphThrottleRetries // a 429/503 says Graph did nothing
		}
		if w.sent[k] > limit {
			t.Errorf("%s was sent %d times", k, w.sent[k])
		}
	}
}

// faultClient builds the client as getOutlookClient does -- the throttle
// retry over the transport -- with ft failing what it matches and an account
// cache that holds m1 in Inbox, so a test can see whether anything local moved.
func faultClient(t *testing.T, ft *backendtest.FaultTransport, timeout time.Duration) (*client, *wireLog) {
	t.Helper()
	ft.Next = mockTransport(fakeGraph)
	wire := &wireLog{next: ft, sent: map[string]int{}}
	acct := cachedir.At(t.TempDir())
	if err := msg.Store(acct, "m1", []byte(fakeMIME), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acct, "Inbox", []email.ID{"m1"}); err != nil {
		t.Fatal(err)
	}
	return &client{
		config:  &cfg_g.Config{AccountCache: acct, Policy: cfg_g.Policy{Limit: 10}},
		account: cfg_acc.AccountConfig{Name: "test", Type: "outlook"},
		client:  &http.Client{Transport: &throttleTransport{base: wire}, Timeout: timeout},
	}, wire
}

// cacheState lists every file in the account cache with a digest of its
// contents, so a test can see that a failed mutator wrote nothing local.
func cacheState(t *testing.T, c *client) string {
	t.Helper()
	root := c.config.AccountCache.Path()
	var sb strings.Builder
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		fmt.Fprintf(&sb, "%s %x\n", strings.TrimPrefix(path, root), sha256.Sum256(b))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

// requestTo picks the requests a fault hits by "METHOD /path-suffix", so the
// folder listing a mutator starts with is neither failed nor counted.
func requestTo(route string) func(*http.Request) bool {
	method, suffix, _ := strings.Cut(route, " ")
	return func(req *http.Request) bool {
		return req.Method == method && strings.HasSuffix(req.URL.Path, suffix)
	}
}

// graphRoute is one canned Graph answer: the request it matches ("METHOD
// /path-suffix", as requestTo reads it), the status and the body to serve.
type graphRoute struct {
	route string
	code  int
	body  string
}

// routeGraph answers the routes it is given in order and every other
// request as fakeGraph does, so a test can override just the Graph answers
// it cares about.
func routeGraph(routes ...graphRoute) mockTransport {
	return func(req *http.Request) *http.Response {
		for _, r := range routes {
			if requestTo(r.route)(req) {
				return statusResponse(r.code, "", r.body)
			}
		}
		return fakeGraph(req)
	}
}

func isThrottle(f backendtest.Fault) bool {
	return f == backendtest.FaultThrottle || f == backendtest.FaultUnavailable
}

// faultedMutation is one mutator and the request of it that a fault hits.
type faultedMutation struct {
	name   string
	target func(*http.Request) bool
	// retries is whether a 429/503 on target is sent again: postGraphWithRetry
	// does so for move, copy and delete; nothing else retries a non-GET.
	retries bool
	run     func(*client) error
}

var (
	inbox   = label.FromServer("Inbox")
	archive = label.FromServer("Archive")
	m1      = []email.ID{"m1"}
)

func uploadM1(c *client) error {
	_, err := c.UploadRawEmail([]byte(fakeMIME), archive)
	return err
}

var faultedMutations = []faultedMutation{
	{"move", requestTo("POST /move"), true,
		func(c *client) error { return c.MoveEmail(m1, inbox, archive) }},
	{"report spam", requestTo("POST /move"), true,
		func(c *client) error { return c.ReportSpam(m1, inbox) }},
	{"move to inbox", requestTo("POST /move"), true,
		func(c *client) error { return c.MoveToInbox(m1, archive) }},
	{"copy", requestTo("POST /copy"), true,
		func(c *client) error { return c.CopyEmail(m1, inbox, archive) }},
	{"permanent delete", requestTo("POST /permanentDelete"), true,
		func(c *client) error { return c.DeleteMessages(m1, inbox) }},
	{"mark read", requestTo("PATCH /messages/m1"), false,
		func(c *client) error { return c.MarkAsRead(m1) }},
	{"mark unread", requestTo("PATCH /messages/m1"), false,
		func(c *client) error { return c.MarkAsUnread(m1) }},
	{"set flagged", requestTo("PATCH /messages/m1"), false,
		func(c *client) error { return c.SetFlagged(m1, true) }},
	{"set unflagged", requestTo("PATCH /messages/m1"), false,
		func(c *client) error { return c.SetFlagged(m1, false) }},
	{"upload: create", requestTo("POST /me/messages"), false, uploadM1},
	{"upload: file into folder", requestTo("POST /move"), true, uploadM1},
	{"send: sendMail", requestTo("POST /sendMail"), false,
		func(c *client) error { return c.SendEmail([]byte(fakeMIME)) }},
	{"unsubscribe mail", requestTo("POST /sendMail"), false,
		func(c *client) error { return c.sendMail("list@example.invalid", "unsubscribe", []byte("x")) }},
	{"create folder", requestTo("POST /mailFolders"), false,
		func(c *client) error { return c.EnsureLabelExists(label.FromServer("New")) }},
}

// TestMutators_FaultIsAnErrorAndNothingIsResent: every fault that is not
// retried away makes the mutator fail -- a nil after a captive portal's 200,
// or a reply cut off mid-read, reported a move, delete or send that never
// reached Graph. A 429/503 is retried only where it is safe and is seen
// in the request count; a create is never sent twice; and the backend writes
// nothing into the account cache (reindexing after a move is the
// CheckingMailClient decorator's, outside this package).
func TestMutators_FaultIsAnErrorAndNothingIsResent(t *testing.T) {
	for _, op := range faultedMutations {
		for _, f := range backendtest.Faults {
			t.Run(op.name+"/"+f.String(), func(t *testing.T) {
				t.Parallel()
				ft := &backendtest.FaultTransport{Fault: f, Match: op.target}
				c, wire := faultClient(t, ft, faultTestTimeout)
				before := cacheState(t, c)
				start := time.Now()
				err := op.run(c)
				if err == nil {
					t.Fatalf("%s returned nil after %d request(s) failed with %s", op.name, ft.Failed(), f)
				}
				if ft.Failed() < 1 {
					t.Fatalf("the fault never hit the %s request (err %v)", op.name, err)
				}
				want := 1
				if op.retries && isThrottle(f) {
					want = graphThrottleRetries
				}
				if ft.Matched() != want {
					t.Errorf("the faulted request was sent %d times, want %d", ft.Matched(), want)
				}
				if elapsed := time.Since(start); elapsed > 5*faultTestTimeout {
					t.Errorf("took %v to fail", elapsed)
				}
				wire.assertNoCreateResent(t, op.retries && isThrottle(f))
				if after := cacheState(t, c); after != before {
					t.Errorf("the account cache changed:\n%s\nbecame\n%s", before, after)
				}
			})
		}
	}
}

// TestMutators_OneThrottleIsRetriedOnlyWhereSafe: Graph's 429/503 with
// Retry-After says the request was not acted on, so move, copy and delete
// send it again and succeed; the others report it rather than resend.
func TestMutators_OneThrottleIsRetriedOnlyWhereSafe(t *testing.T) {
	for _, op := range faultedMutations {
		for _, f := range []backendtest.Fault{backendtest.FaultThrottle, backendtest.FaultUnavailable} {
			t.Run(op.name+"/"+f.String(), func(t *testing.T) {
				t.Parallel()
				ft := &backendtest.FaultTransport{Fault: f, Match: op.target, Times: 1}
				c, wire := faultClient(t, ft, faultTestTimeout)
				err := op.run(c)
				if !op.retries {
					if err == nil || ft.Matched() != 1 {
						t.Errorf("err %v after %d request(s); want the %s reported, sent once", err, ft.Matched(), f)
					}
					return
				}
				if err != nil || ft.Matched() != 2 {
					t.Errorf("err %v after %d request(s); want success on the retry", err, ft.Matched())
				}
				wire.assertNoCreateResent(t, true)
			})
		}
	}
}

// TestMutators_SucceedWithoutFaults keeps the fault tables honest: the fake
// Graph answers every mutator, so their failures come from the fault alone.
func TestMutators_SucceedWithoutFaults(t *testing.T) {
	for _, op := range faultedMutations {
		ft := &backendtest.FaultTransport{Match: op.target}
		c, _ := faultClient(t, ft, faultTestTimeout)
		if err := op.run(c); err != nil || ft.Matched() != 1 {
			t.Errorf("%s: err %v, target sent %d times", op.name, err, ft.Matched())
		}
	}
}

// TestDownload_FaultIsNeverCached: a download that fails -- throttled past
// its retries, refused, cut off, or answered by something that is not Graph
// -- is an error and leaves nothing in the message cache, where a partial or
// foreign body would be served as the message from then on. One 429/503 is
// retried away and the message is cached.
func TestDownload_FaultIsNeverCached(t *testing.T) {
	cases := []struct {
		fault     backendtest.Fault
		times     int
		wantSent  int
		wantFound bool
	}{
		{backendtest.FaultNone, 0, 1, true},
		{backendtest.FaultThrottle, 1, 2, true},
		{backendtest.FaultUnavailable, 1, 2, true},
		{backendtest.FaultThrottle, 0, graphThrottleRetries, false},
		{backendtest.FaultUnavailable, 0, graphThrottleRetries, false},
		{backendtest.FaultServerError, 0, 1, false},
		{backendtest.FaultTruncated, 0, 1, false},
		{backendtest.FaultGarbage, 0, 1, false},
		{backendtest.FaultReset, 0, 1, false},
		{backendtest.FaultStall, 0, 1, false},
	}
	fetches := map[string]func(context.Context, *client, email.ID) error{
		"raw": func(ctx context.Context, c *client, id email.ID) error {
			_, err := c.GetRawMessageContext(ctx, id)
			return err
		},
		"prefetch": func(ctx context.Context, c *client, id email.ID) error {
			return c.PrefetchMessagesContext(ctx, []email.ID{id})
		},
	}
	for name, fetch := range fetches {
		for _, tc := range cases {
			t.Run(name+"/"+tc.fault.String(), func(t *testing.T) {
				t.Parallel()
				ft := &backendtest.FaultTransport{Fault: tc.fault, Times: tc.times,
					Match: requestTo("GET /$value")}
				c, _ := faultClient(t, ft, 0)
				ctx, cancel := context.WithTimeout(t.Context(), faultTestTimeout)
				defer cancel()
				err := fetch(ctx, c, "m2")
				if (err == nil) != tc.wantFound || ft.Matched() != tc.wantSent {
					t.Errorf("err %v after %d request(s); want success %v after %d", err, ft.Matched(), tc.wantFound, tc.wantSent)
				}
				if got, err := msg.Exists(c.config.AccountCache, "m2"); err != nil || got != tc.wantFound {
					t.Errorf("cached = %v (%v), want %v", got, err, tc.wantFound)
				}
			})
		}
	}
}

// TestFetchAndDownloadEmails_FailedListingKeepsTheFolderIndex: the sync is
// the one place this backend writes the folder index; a listing that failed
// must not replace it with nothing.
func TestFetchAndDownloadEmails_FailedListingKeepsTheFolderIndex(t *testing.T) {
	for _, f := range backendtest.Faults {
		t.Run(f.String(), func(t *testing.T) {
			t.Parallel()
			ft := &backendtest.FaultTransport{Fault: f, Match: requestTo("GET /messages")}
			c, _ := faultClient(t, ft, faultTestTimeout)
			if _, err := c.FetchAndDownloadEmails(inbox, ""); err == nil {
				t.Fatalf("sync returned nil after the listing failed with %s", f)
			}
			ids, err := folderindex.IDs(c.config.AccountCache, "Inbox")
			if err != nil || len(ids) != 1 || ids[0] != "m1" {
				t.Errorf("the folder index is %v (%v), want [m1]", ids, err)
			}
		})
	}
}

// TestContextMethods_StallEndsAtTheDeadline: a server that stops answering
// holds a context-taking call only until its caller's deadline. The client
// has no Timeout here, so it is the context that ends the wait.
func TestContextMethods_StallEndsAtTheDeadline(t *testing.T) {
	calls := map[string]func(context.Context, *client) error{
		"GetRawMessageContext": func(ctx context.Context, c *client) error {
			_, err := c.GetRawMessageContext(ctx, "m2")
			return err
		},
		"PrefetchMessagesContext": func(ctx context.Context, c *client) error {
			return c.PrefetchMessagesContext(ctx, []email.ID{"m2"})
		},
		"LatestInboxIDs": func(ctx context.Context, c *client) error {
			_, err := c.LatestInboxIDs(ctx, 10)
			return err
		},
		"InboxMessageBefore": func(ctx context.Context, c *client) error {
			_, _, err := c.InboxMessageBefore(ctx, time.Now())
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, _ := faultClient(t, &backendtest.FaultTransport{Fault: backendtest.FaultStall}, 0)
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			start := time.Now()
			err := call(ctx, c)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("err = %v, want the deadline", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Errorf("returned %v after the deadline", elapsed)
			}
		})
	}
}

// TestGetOutlookClient_BoundsEveryRequest: the mutators take no context, so
// the production client's Timeout is what ends one a stalled server holds,
// and its throttle layer is what the tables above rely on for GET retries.
func TestGetOutlookClient_BoundsEveryRequest(t *testing.T) {
	hc := getOutlookClient(&cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: t.TempDir()}}, "test", nil, false)
	if hc.Timeout <= 0 {
		t.Error("the Graph client has no Timeout: a stalled mutator would hang forever")
	}
	if _, ok := hc.Transport.(*throttleTransport); !ok {
		t.Errorf("transport is %T, want the throttle retry outermost", hc.Transport)
	}
}

// TestLooksLikeMIME: the download refuses what is not a message even when the
// portal calls it text/plain, and accepts a message whatever Graph labels it.
func TestLooksLikeMIME(t *testing.T) {
	cases := []struct {
		contentType, body string
		want              bool
	}{
		{"text/plain", fakeMIME, true},
		{"", "X-Odd.Name_1: v\n\nbody", true},
		{"application/octet-stream", "Subject:\r\n\r\n", true},
		{"text/plain", "<html><body>Sign in</body></html>", false},
		{"text/plain", "Sign in: to the hotel Wi-Fi", false},
		{"text/plain", "", false},
		{"text/html; charset=utf-8", fakeMIME, false},
		{"application/json", `{"error":{"code":"x"}}`, false},
	}
	for _, tc := range cases {
		if got := looksLikeMIME(tc.contentType, []byte(tc.body)); got != tc.want {
			t.Errorf("looksLikeMIME(%q, %.30q) = %v, want %v", tc.contentType, tc.body, got, tc.want)
		}
	}
}

// TestDestroyBatch_CountsOnlyWhatGraphConfirmed: the Junk purge counts a
// message destroyed only on Graph's own answer. It used to count a captive
// portal's 200, so a purge that deleted nothing reported progress -- and the
// paging loop, seeing progress, asked again. Against the fake only.
func TestDestroyBatch_CountsOnlyWhatGraphConfirmed(t *testing.T) {
	for _, f := range []backendtest.Fault{backendtest.FaultNone, backendtest.FaultServerError,
		backendtest.FaultGarbage, backendtest.FaultTruncated, backendtest.FaultReset} {
		ft := &backendtest.FaultTransport{Fault: f, Match: requestTo("POST /permanentDelete")}
		c, _ := faultClient(t, ft, faultTestTimeout)
		c.rep = report.Discard()
		want := 0
		if f == backendtest.FaultNone {
			want = 1
		}
		if got := c.destroyBatch(m1); got != want {
			t.Errorf("%s: destroyed %d, want %d", f, got, want)
		}
	}
}

// TestFolderLookupFault_CreatesNoFolder: a mutator whose destination lookup
// fails falls back to EnsureLabelExists. The folder exists, so a failed or
// throttled listing must end in an error or a retried success -- never in a
// POST that creates a second folder of the same name.
func TestFolderLookupFault_CreatesNoFolder(t *testing.T) {
	ops := map[string]func(*client) error{
		"move":   func(c *client) error { return c.MoveEmail(m1, inbox, archive) },
		"copy":   func(c *client) error { return c.CopyEmail(m1, inbox, archive) },
		"upload": uploadM1,
	}
	for name, op := range ops {
		for _, f := range backendtest.Faults {
			for _, times := range []int{0, 1} {
				t.Run(fmt.Sprintf("%s/%s/times=%d", name, f, times), func(t *testing.T) {
					t.Parallel()
					ft := &backendtest.FaultTransport{Fault: f, Times: times, Match: requestTo("GET /mailFolders")}
					c, wire := faultClient(t, ft, faultTestTimeout)
					err := op(c)
					if times == 0 && err == nil {
						t.Errorf("nil after every folder listing failed with %s", f)
					}
					if n := wire.sent["POST /v1.0/me/mailFolders"]; n != 0 {
						t.Errorf("created the folder %d time(s) (err %v)", n, err)
					}
				})
			}
		}
	}
}

// TestConversationFinder_FaultIsAnError: a fault on the messages or
// folders stage is an error, never a nil with an empty answer the caller
// would read as "no candidates", and nothing is downloaded or cached --
// the finder fetches ids and folder names only. One throttle on a GET is
// retried away by the throttle transport and succeeds.
func TestConversationFinder_FaultIsAnError(t *testing.T) {
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	ops := []struct {
		name  string
		match func(*http.Request) bool
		run   func(ctx context.Context, c *client) error
	}{
		{"ConversationCandidates", requestTo("GET /messages"), func(ctx context.Context, c *client) error {
			_, err := c.ConversationCandidates(ctx, "imm-m1")
			return err
		}},
		{"RecentWith", requestTo("GET /messages"), func(ctx context.Context, c *client) error {
			_, err := c.RecentWith(ctx, "alice@example.com", []string{"me@example.com"}, since, 200)
			return err
		}},
	}
	for _, op := range ops {
		for _, f := range backendtest.Faults {
			t.Run(op.name+"/"+f.String(), func(t *testing.T) {
				t.Parallel()
				ft := &backendtest.FaultTransport{Fault: f, Match: op.match, Times: 1}
				c, _ := faultClient(t, ft, faultTestTimeout)
				c.immutableIDs = true
				// The faultedClient fake (fakeGraph) has no conversation
				// messages; fault the conversation transport instead by
				// pointing the client at the convTransport through ft.
				tr := &convTransport{immutable: true}
				ft.Next = tr
				c.client = &http.Client{Transport: &throttleTransport{base: ft}, Timeout: faultTestTimeout}
				ctx := context.Background()
				if f == backendtest.FaultStall {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, stallLimitTime)
					defer cancel()
				}
				err := op.run(ctx, c)
				if ft.Matched() == 0 {
					t.Fatalf("the matcher never saw a %s request (err %v)", op.name, err)
				}
				if err == nil && ft.Failed() > 0 && !isThrottle(f) {
					t.Errorf("err = nil after %v; want the failure reported", f)
				}
				if err != nil && f == backendtest.FaultThrottle {
					t.Errorf("err = %v after one throttle; want the retry to succeed", err)
				}
			})
		}
	}
}

const stallLimitTime = 200 * time.Millisecond
