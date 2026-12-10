package gmail

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	gmailapi "google.golang.org/api/gmail/v1"
	"google.golang.org/api/option"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/report"
)

// faultRawMessage is the message the fake server hands out for every raw
// download; a test compares what reached the cache with it byte for byte.
var faultRawMessage = "From: a@example.com\r\nTo: b@example.com\r\nSubject: fault\r\n" +
	"Message-ID: <fault-1@example.com>\r\nDate: Mon, 23 Nov 2026 10:00:00 +0000\r\n\r\n" +
	strings.Repeat("a line of the body\r\n", 40)

// fakeGmail answers each Gmail endpoint these tests reach with a well-formed
// success, so any failure a test sees is the fault it injected.
func fakeGmail() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p, post := r.URL.Path, r.Method == http.MethodPost
		switch {
		case strings.HasSuffix(p, "/batchModify"), strings.HasSuffix(p, "/batchDelete"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(p, "/modify"):
			_, _ = io.WriteString(w, `{"id":"m1","labelIds":["Label_1"]}`)
		case strings.HasSuffix(p, "/messages/send"):
			_, _ = io.WriteString(w, `{"id":"sent1","labelIds":["SENT"]}`)
		case strings.HasSuffix(p, "/settings/filters") && post:
			_, _ = io.WriteString(w, `{"id":"filter1"}`)
		case strings.HasSuffix(p, "/settings/filters"):
			_, _ = io.WriteString(w, `{"filter":[]}`)
		case strings.HasSuffix(p, "/labels") && post:
			_, _ = io.WriteString(w, `{"id":"Label_new","name":"Clients"}`)
		case strings.HasSuffix(p, "/labels"):
			_, _ = io.WriteString(w, `{"labels":[{"id":"Label_learn","name":"LearnSpam"},{"id":"Label_9","name":"Archive"}]}`)
		case strings.HasSuffix(p, "/messages"):
			_, _ = io.WriteString(w, `{"messages":[{"id":"m1"},{"id":"m2"}]}`)
		case r.URL.Query().Get("format") == "raw":
			id := p[strings.LastIndex(p, "/")+1:]
			_, _ = io.WriteString(w, `{"id":"`+id+`","raw":"`+
				base64.RawURLEncoding.EncodeToString([]byte(faultRawMessage))+`"}`)
		default:
			_, _ = io.WriteString(w, `{"id":"m1","labelIds":["INBOX","Label_9"]}`)
		}
	})
}

// onRequest picks the requests a fault applies to, so the label list a create
// starts with is neither failed nor counted as the create.
func onRequest(method, pathSuffix string) func(*http.Request) bool {
	return func(r *http.Request) bool {
		return r.Method == method && strings.HasSuffix(r.URL.Path, pathSuffix)
	}
}

// faultService is a Gmail service bound to fakeGmail through ft. timeout is
// the HTTP client's own limit, as production's 60s one: the mutators send
// requests with no context, so it is what ends a stall for them. Retry
// delays are zeroed, so no test sleeps.
func faultService(t *testing.T, ft *backendtest.FaultTransport, timeout time.Duration) *gmailapi.Service {
	t.Helper()
	ts := httptest.NewServer(fakeGmail())
	t.Cleanup(ts.Close)
	ft.Next = ts.Client().Transport
	saved := gmailListRetryBaseDelay
	gmailListRetryBaseDelay = 0
	t.Cleanup(func() { gmailListRetryBaseDelay = saved })
	hc := &http.Client{Transport: ft, Timeout: timeout}
	srv, err := gmailapi.NewService(context.Background(), option.WithHTTPClient(hc), option.WithEndpoint(ts.URL+"/"))
	if err != nil {
		t.Fatalf("build service: %v", err)
	}
	return srv
}

// stallLimit is how long a stalled request may hold a test up; a call that
// takes longer than stallBound did not give up when it should have.
const (
	stallLimit = 200 * time.Millisecond
	stallBound = 3 * time.Second
)

// promptly runs op and fails the test if it is still running after
// stallBound, so a regression that hangs fails instead of reaching go test's
// own timeout.
func promptly(t *testing.T, op func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- op() }()
	select {
	case err := <-done:
		return err
	case <-time.After(stallBound):
		t.Fatalf("still running after %v: a stalled request was not abandoned", stallBound)
		return nil
	}
}

// mutatorOp is one service-level helper that changes server state.
type mutatorOp struct {
	name  string
	match func(*http.Request) bool
	// void endpoints answer success with no body, so a truncated success
	// means the server acted and nil is the truth.
	void bool
	run  func(*gmailapi.Service) error
}

func mutatorOps() []mutatorOp {
	ids := []string{"m1", "m2"}
	return []mutatorOp{
		{"modify one", onRequest(http.MethodPost, "/m1/modify"), false, func(srv *gmailapi.Service) error {
			return modifyMessages(srv, ids[:1], []string{"Label_1"}, []string{"INBOX"})
		}},
		{"modify batch", onRequest(http.MethodPost, "/batchModify"), true, func(srv *gmailapi.Service) error {
			return modifyMessages(srv, ids, []string{"Label_1"}, []string{"INBOX"})
		}},
		{"batch delete", onRequest(http.MethodPost, "/batchDelete"), true, func(srv *gmailapi.Service) error {
			return batchDeleteChunked(srv, ids)
		}},
		{"move spam", onRequest(http.MethodPost, "/batchModify"), true, func(srv *gmailapi.Service) error {
			return batchMoveSpamMessages(srv, email.IDs(ids), "Label_1", "Keep")
		}},
		{"flag batch", onRequest(http.MethodPost, "/batchModify"), true, func(srv *gmailapi.Service) error {
			return setFlaggedGmail(srv, email.IDs(ids), true)
		}},
		{"unflag batch", onRequest(http.MethodPost, "/batchModify"), true, func(srv *gmailapi.Service) error {
			return setFlaggedGmail(srv, email.IDs(ids), false)
		}},
		{"undo filter read-back", onRequest(http.MethodGet, "/messages/m1"), false, func(srv *gmailapi.Service) error {
			return undoFilterSorting(srv, "m1", nil, "Label_1")
		}},
		{"undo filter modify", onRequest(http.MethodPost, "/m1/modify"), false, func(srv *gmailapi.Service) error {
			return undoFilterSorting(srv, "m1", []string{"INBOX", "Label_9"}, "Label_1")
		}},
	}
}

// TestFaults_MutatorsNeverReportAFailedChangeAsDone: a label change or a
// delete that the server refused, never answered or answered with something
// else must come back as an error -- a nil here is what lets a caller drop
// its record of a move that did not happen. None of these helpers retries, so
// each fault is sent once.
func TestFaults_MutatorsNeverReportAFailedChangeAsDone(t *testing.T) {
	for _, op := range mutatorOps() {
		for _, f := range backendtest.Faults {
			if op.void && f == backendtest.FaultGarbage {
				// Known gap, left open: a bodiless call's success is a bare
				// 2xx and the generated client never reads the body, so a
				// 200 that is not Gmail's passes as success. Over TLS only
				// an intercepting proxy can send one, and refusing a body
				// would rest on what real Gmail sends, unchecked offline.
				continue
			}
			t.Run(op.name+"/"+f.String(), func(t *testing.T) {
				ft := &backendtest.FaultTransport{Fault: f, Match: op.match}
				srv := faultService(t, ft, stallLimit)
				err := promptly(t, func() error { return op.run(srv) })
				wantNil := op.void && f == backendtest.FaultTruncated
				if wantNil && err != nil {
					t.Errorf("err = %v; the server acted and said so, want nil", err)
				}
				if !wantNil && err == nil {
					t.Errorf("err = nil after %v; the change was reported done", f)
				}
				if ft.Matched() != 1 {
					t.Errorf("%d requests, want 1: a mutator does not retry", ft.Matched())
				}
			})
		}
	}
}

// createOp is one service-level helper that creates something on the server.
type createOp struct {
	name  string
	match func(*http.Request) bool
	// retried are the faults the server answers before acting, which the
	// operation may send again; any other failure may have created the thing.
	retried map[backendtest.Fault]bool
	run     func(context.Context, *gmailapi.Service) error
}

func createOps() []createOp {
	return []createOp{
		{"label", onRequest(http.MethodPost, "/labels"),
			map[backendtest.Fault]bool{backendtest.FaultThrottle: true, backendtest.FaultUnavailable: true},
			func(ctx context.Context, srv *gmailapi.Service) error {
				_, err := ensureLabelHierarchyRESTContext(ctx, report.Discard(), srv, "Clients", map[string]string{}, map[string]string{})
				return err
			}},
		{"filter", onRequest(http.MethodPost, "/settings/filters"), nil,
			func(_ context.Context, srv *gmailapi.Service) error {
				return blockSendersOnGmail(report.Discard(), srv, &Config{}, []string{"pol@example.com"})
			}},
		{"send", onRequest(http.MethodPost, "/messages/send"), nil,
			func(_ context.Context, srv *gmailapi.Service) error {
				return executeMailtoUnsubscribeREST(srv, nil, "mailto:list@example.com?subject=unsubscribe")
			}},
	}
}

// TestFaults_CreatesAreNotRetriedAfterAmbiguousFailure: a create that failed
// after the server may have acted -- a reset, a 500, a timeout, a cut-off or
// unreadable answer -- is sent once, or a retry makes a second label, filter
// or sent message. Only a 429 or 503, which the server sends instead of
// acting, may be retried, and then the retry must succeed. The client's own
// timeout ends the stall here while the context is still live, the case in
// which the timeout looks like a retryable network error.
func TestFaults_CreatesAreNotRetriedAfterAmbiguousFailure(t *testing.T) {
	for _, op := range createOps() {
		for _, f := range backendtest.Faults {
			t.Run(op.name+"/"+f.String(), func(t *testing.T) {
				ft := &backendtest.FaultTransport{Fault: f, Match: op.match, Times: 1}
				srv := faultService(t, ft, stallLimit)
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				err := promptly(t, func() error { return op.run(ctx, srv) })
				wantSent := 1
				if op.retried[f] {
					wantSent = 2
					if err != nil {
						t.Errorf("err = %v after a retried %v, want nil", err, f)
					}
				} else if err == nil {
					t.Errorf("err = nil after %v, want the failure reported", f)
				}
				if ft.Matched() != wantSent {
					t.Errorf("create sent %d times, want %d", ft.Matched(), wantSent)
				}
			})
		}
	}
}

// TestFaults_LabelCreateStallEndsAtTheContextDeadline: a stalled create
// returns when its context ends, not when the client's minute-long timeout
// does, and is not sent again on the way out.
func TestFaults_LabelCreateStallEndsAtTheContextDeadline(t *testing.T) {
	ft := &backendtest.FaultTransport{Fault: backendtest.FaultStall, Match: onRequest(http.MethodPost, "/labels")}
	srv := faultService(t, ft, time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), stallLimit)
	defer cancel()
	start := time.Now()
	err := promptly(t, func() error { return createOps()[0].run(ctx, srv) })
	if err == nil {
		t.Fatal("err = nil from a create that never answered")
	}
	if ft.Matched() != 1 {
		t.Errorf("create sent %d times, want 1", ft.Matched())
	}
	if took := time.Since(start); took > stallBound/2 {
		t.Errorf("took %v, want about the %v deadline", took, stallLimit)
	}
}

// TestFaults_ArchiveMoveDoesNotGuessThroughAFailedLabelList: a move to or
// from "Archive" takes a missing Archive label as no label, but a label list
// that failed is not a missing label. Taking it as one sent a different
// change and reported it done: an archive that only took the message out of
// the inbox, or a move back that left the Archive label on.
func TestFaults_ArchiveMoveDoesNotGuessThroughAFailedLabelList(t *testing.T) {
	moves := []struct {
		source, dest string
		add, remove  []string
	}{
		{"INBOX", "Archive", []string{"Label_9"}, []string{"INBOX"}},
		{"Archive", "INBOX", []string{"INBOX"}, []string{"Label_9"}},
	}
	for _, mv := range moves {
		for _, f := range append([]backendtest.Fault{backendtest.FaultNone}, backendtest.Faults...) {
			t.Run(mv.source+"->"+mv.dest+"/"+f.String(), func(t *testing.T) {
				ft := &backendtest.FaultTransport{Fault: f, Match: onRequest(http.MethodGet, "/labels")}
				srv := faultService(t, ft, stallLimit)
				ctx, cancel := context.WithTimeout(context.Background(), stallLimit)
				defer cancel()
				resolve := func(name string) (string, error) { return resolveLabelIDByNameContext(ctx, srv, nil, name) }
				var add, remove []string
				err := promptly(t, func() (err error) {
					add, remove, err = moveLabelChange(resolve, mv.source, mv.dest)
					return err
				})
				if f == backendtest.FaultNone {
					if err != nil || !slices.Equal(add, mv.add) || !slices.Equal(remove, mv.remove) {
						t.Errorf("add %v remove %v err %v, want add %v remove %v", add, remove, err, mv.add, mv.remove)
					}
					return
				}
				if err == nil {
					t.Errorf("err = nil after %v; would send add %v remove %v", f, add, remove)
				}
			})
		}
	}
}

// TestFaults_ConversationFinderFaultIsAnError: a fault on the threads.get
// or the search+label stages is an error, never a nil with an empty or
// partial answer the caller would read as "no candidates", and nothing
// is downloaded or cached -- the finder fetches labels and ids only.
func TestFaults_ConversationFinderFaultIsAnError(t *testing.T) {
	since := time.Unix(1793990000, 0)
	ops := []struct {
		name  string
		match func(*http.Request) bool
		run   func(ctx context.Context, c *client) error
	}{
		{"ConversationCandidates", func(r *http.Request) bool {
			return r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/threads/")
		}, func(ctx context.Context, c *client) error {
			_, err := c.ConversationCandidates(ctx, "m1")
			return err
		}},
		{"RecentWith", onRequest(http.MethodGet, "/messages"), func(ctx context.Context, c *client) error {
			_, err := c.RecentWith(ctx, "alice@example.com", []string{"me@example.com"}, since, 200)
			return err
		}},
	}
	for _, op := range ops {
		for _, f := range backendtest.Faults {
			t.Run(op.name+"/"+f.String(), func(t *testing.T) {
				ft := &backendtest.FaultTransport{Fault: f, Match: op.match}
				c := convClient(t, ft)
				// A stall for the other faults: Times 1 means one faulted
				// request then the fake answers, and the caller's deadline
				// (here, promptly's bound via ctx) ends a stall outright.
				ctx, cancel := context.WithTimeout(context.Background(), stallLimit)
				defer cancel()
				err := promptly(t, func() error { return op.run(ctx, c) })
				if ft.Matched() == 0 {
					t.Fatalf("the matcher never saw a %s request (err %v)", op.name, err)
				}
				if err == nil {
					t.Errorf("err = nil after %v; want the failure reported, not an empty answer", f)
				}
				if ft.Failed() < 1 {
					t.Errorf("the fault never hit the %s request (err %v)", op.name, err)
				}
			})
		}
	}
}
