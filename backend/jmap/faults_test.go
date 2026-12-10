package jmap

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	mailemail "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// clientTimeout stands in for init's 60s client timeout: the methods without
// a context rely on it alone to end a stalled request. It is short only for
// the stall, so a loaded -race run cannot time out a request that answers.
func clientTimeout(fault backendtest.Fault) time.Duration {
	if fault == backendtest.FaultStall {
		return 100 * time.Millisecond
	}
	return 10 * time.Second
}

// everyFault is backendtest.Faults plus a control row, so a table that sees
// no error under a fault can be told apart from one whose fake never worked.
var everyFault = append([]backendtest.Fault{backendtest.FaultNone}, backendtest.Faults...)

// TestMutators_NeverReportSuccessTheServerDidNotConfirm: a move, delete,
// spam report or read flag that returns nil is taken as done -- the caller
// reindexes the cache and records undo from it -- so nil after a fault is
// allowed only when the server shows the change applied and a retry is
// visible in the request count. An error is always allowed: a truncated
// answer means the server acted and the client cannot know it.
func TestMutators_NeverReportSuccessTheServerDidNotConfirm(t *testing.T) {
	noRetryDelay(t)
	ids := []mailemail.ID{"m1", "m2"}
	ops := []struct {
		name    string
		destroy bool
		run     func(c *client) error
	}{
		{"MoveEmail", false, func(c *client) error {
			return c.MoveEmail(ids, label.FromServer("Inbox"), label.FromServer("Archive"))
		}},
		{"DeleteMessages", true, func(c *client) error { return c.DeleteMessages(ids, label.FromServer("Inbox")) }},
		{"ReportSpam", false, func(c *client) error { return c.ReportSpam(ids, label.FromServer("Inbox")) }},
		{"MoveToInbox", false, func(c *client) error { return c.MoveToInbox(ids, label.FromServer("Spam")) }},
		{"MarkAsRead", false, func(c *client) error { return c.MarkAsRead(ids) }},
		{"MarkAsUnread", false, func(c *client) error { return c.MarkAsUnread(ids) }},
		{"SetFlagged", false, func(c *client) error { return c.SetFlagged(ids, true) }},
		{"SetUnflagged", false, func(c *client) error { return c.SetFlagged(ids, false) }},
	}
	for _, op := range ops {
		for _, fault := range everyFault {
			t.Run(op.name+"/"+fault.String(), func(t *testing.T) {
				server := newFakeJMAP()
				ft := &backendtest.FaultTransport{Fault: fault, Match: callsMethod("Email/set"), Times: 1}
				c := faultedClient(t, server, ft, clientTimeout(fault))

				err := op.run(c)
				if err != nil {
					if fault == backendtest.FaultNone {
						t.Fatalf("no fault, yet %s failed: %v", op.name, err)
					}
					if err.Error() == "" {
						t.Errorf("%s failed under %s with an empty error message", op.name, fault)
					}
					return
				}
				if !server.appliedTo(ids, op.destroy) {
					t.Errorf("%s returned nil under %s, but the server applied nothing", op.name, fault)
				}
				if ft.Failed() > 0 && ft.Matched() < 2 {
					t.Errorf("%s returned nil under %s without a retry (%d request)", op.name, fault, ft.Matched())
				}
			})
		}
	}
}

// TestMutators_MethodErrorIsNotSuccess: a 200 whose Email/set answer is a
// method-level error (serverFail, overQuota...) carries no notUpdated or
// notDestroyed map, so a reader that looks only at those maps sees nothing
// refused and reports success for a change the server never made. This is
// not one of the transport faults; it is the server failing inside a good
// HTTP exchange.
func TestMutators_MethodErrorIsNotSuccess(t *testing.T) {
	ids := []mailemail.ID{"m1"}
	ops := map[string]func(c *client) error{
		"MoveEmail": func(c *client) error {
			return c.MoveEmail(ids, label.FromServer("Inbox"), label.FromServer("Archive"))
		},
		"DeleteMessages": func(c *client) error { return c.DeleteMessages(ids, label.FromServer("Inbox")) },
		"ReportSpam":     func(c *client) error { return c.ReportSpam(ids, label.FromServer("Inbox")) },
		"MoveToInbox":    func(c *client) error { return c.MoveToInbox(ids, label.FromServer("Spam")) },
		"MarkAsRead":     func(c *client) error { return c.MarkAsRead(ids) },
		"SetFlagged":     func(c *client) error { return c.SetFlagged(ids, true) },
	}
	for name, run := range ops {
		t.Run(name, func(t *testing.T) {
			server := newFakeJMAP()
			server.methodError = "serverFail"
			c := faultedClient(t, server, &backendtest.FaultTransport{}, clientTimeout(backendtest.FaultNone))
			if err := run(c); err == nil {
				t.Errorf("%s returned nil although the server answered Email/set with serverFail", name)
			}
		})
	}
}

// TestGetRawMessage_NeverCachesWhatWasNotFullyDownloaded: the message cache
// is read back as the message forever after, so a body cut off mid-download
// or a proxy's HTML page must never be stored as one. Faults hit either the
// Email/get that resolves the blob or the blob download itself; a stall must
// end with the caller's deadline instead of hanging.
func TestGetRawMessage_NeverCachesWhatWasNotFullyDownloaded(t *testing.T) {
	noRetryDelay(t)
	stages := map[string]func(*http.Request) bool{
		"Email/get": callsMethod("Email/get"),
		"download":  hitsPath("/download/"),
	}
	for stage, match := range stages {
		for _, fault := range everyFault {
			t.Run(stage+"/"+fault.String(), func(t *testing.T) {
				server := newFakeJMAP()
				ft := &backendtest.FaultTransport{Fault: fault, Match: match, Times: 1}
				c := faultedClient(t, server, ft, 0)
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				if fault == backendtest.FaultStall {
					ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
				}
				defer cancel()

				start := time.Now()
				got, err := c.GetRawMessageContext(ctx, "m1")
				if took := time.Since(start); took > time.Second {
					t.Errorf("GetRawMessageContext took %v under %s; the deadline was not honoured", took, fault)
				}
				want := server.raw["m1"]
				assertCachedIsWhole(t, c, "m1", want)
				if err != nil {
					if fault == backendtest.FaultNone {
						t.Fatalf("no fault, yet the download failed: %v", err)
					}
					return
				}
				if !bytes.Equal(got, want) {
					t.Errorf("under %s the download returned %q, not the message", fault, got)
				}
				if ft.Failed() > 0 && ft.Matched() < 2 {
					t.Errorf("succeeded under %s without a retry (%d request)", fault, ft.Matched())
				}
				if ok, _ := msg.Exists(c.config.AccountCache, "m1"); !ok {
					t.Errorf("a successful download under %s was not cached", fault)
				}
			})
		}
	}
}

// assertCachedIsWhole fails if the cache holds anything for id other than
// the complete message.
func assertCachedIsWhole(t *testing.T, c *client, id mailemail.ID, want []byte) {
	t.Helper()
	ok, err := msg.Exists(c.config.AccountCache, id)
	if err != nil || !ok {
		return
	}
	cached, err := msg.Read(c.config.AccountCache, id)
	if err != nil {
		t.Fatalf("read cached %s: %v", id, err)
	}
	if !bytes.Equal(cached, want) {
		t.Errorf("the cache holds %q for %s, not the message", cached, id)
	}
}

// TestFetchAndDownloadEmails_FailedListingKeepsTheFolderIndex: the folder
// index is the backend's one local record of what a folder holds, so a
// listing that failed must leave the previous one in place rather than
// record an empty or partial folder.
func TestFetchAndDownloadEmails_FailedListingKeepsTheFolderIndex(t *testing.T) {
	noRetryDelay(t)
	seeded := []mailemail.ID{"old-1", "old-2"}
	for _, method := range []string{"Email/query", "Email/get"} {
		for _, fault := range everyFault {
			t.Run(method+"/"+fault.String(), func(t *testing.T) {
				server := newFakeJMAP()
				ft := &backendtest.FaultTransport{Fault: fault, Match: callsMethod(method), Times: 1}
				c := faultedClient(t, server, ft, clientTimeout(fault))
				if err := folderindex.ReplaceAll(c.config.AccountCache, "Inbox", seeded); err != nil {
					t.Fatal(err)
				}

				_, err := c.FetchAndDownloadEmails(label.FromServer("Inbox"), "")
				got, idxErr := folderindex.IDs(c.config.AccountCache, "Inbox")
				if idxErr != nil {
					t.Fatal(idxErr)
				}
				want := []mailemail.ID{"m1", "m2"}
				if err != nil {
					if fault == backendtest.FaultNone {
						t.Fatalf("no fault, yet the listing failed: %v", err)
					}
					want = seeded
				}
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Errorf("under %s (err %v) the folder index is %v, want %v", fault, err, got, want)
				}
				for _, id := range []mailemail.ID{"m1", "m2"} {
					assertCachedIsWhole(t, c, id, server.raw[string(id)])
				}
			})
		}
	}
}

// TestUploadRawEmail_AmbiguousFailureIsNotRetried: Email/import creates a
// message, and nothing dedupes a second import of the same bytes into a
// mailbox, so after a failure the server may have acted on (reset, 500,
// stall, a cut-off answer) resending it would file the message twice. A 429
// or 503 is a refusal and could be retried; the blob upload itself is
// harmless to repeat (an unused blob expires), but is counted too.
func TestUploadRawEmail_AmbiguousFailureIsNotRetried(t *testing.T) {
	noRetryDelay(t)
	raw := newFakeJMAP().raw["m1"]
	stages := map[string]func(*http.Request) bool{
		"upload":       hitsPath("/upload/"),
		"Email/import": callsMethod("Email/import"),
	}
	for stage, match := range stages {
		for _, fault := range everyFault {
			t.Run(stage+"/"+fault.String(), func(t *testing.T) {
				server := newFakeJMAP()
				ft := &backendtest.FaultTransport{Fault: fault, Match: match, Times: 1}
				c := faultedClient(t, server, ft, clientTimeout(fault))

				id, err := c.UploadRawEmail(raw, label.FromServer("Archive"))
				if n := server.importCount(); n > 1 {
					t.Errorf("under %s the message was imported %d times", fault, n)
				}
				refusal := fault == backendtest.FaultThrottle || fault == backendtest.FaultUnavailable
				if !refusal && ft.Matched() > 1 {
					t.Errorf("%s was sent %d times after an ambiguous %s", stage, ft.Matched(), fault)
				}
				if err != nil {
					if fault == backendtest.FaultNone {
						t.Fatalf("no fault, yet the upload failed: %v", err)
					}
					return
				}
				if id == "" || server.importCount() != 1 {
					t.Errorf("UploadRawEmail returned %q, nil under %s with %d imports", id, fault, server.importCount())
				}
			})
		}
	}
}

// TestConversationFinder_FaultIsAnErrorAndCachesNothing: a fault on any
// stage of either finder call is an error, never a nil with a partial or
// empty answer (which the caller would read as "the server has no
// candidates"), and nothing reaches the cache -- the finder downloads no
// body, so a faulted stage must not have stored one either. One throttle
// is retried away by the API retry and succeeds.
func TestConversationFinder_FaultIsAnErrorAndCachesNothing(t *testing.T) {
	noRetryDelay(t)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	ops := []struct {
		name  string
		match func(*http.Request) bool
		run   func(c *client) error
	}{{"ConversationCandidates", callsMethod("Thread/get"), func(c *client) error {
		_, err := c.ConversationCandidates(context.Background(), "m1")
		return err
	}}, {"RecentWith", callsMethod("Email/query"), func(c *client) error {
		_, err := c.RecentWith(context.Background(), "alice@example.com", []string{"me@example.com"}, since, 200)
		return err
	}}}
	for _, op := range ops {
		for _, fault := range everyFault {
			t.Run(op.name+"/"+fault.String(), func(t *testing.T) {
				server := conversationServer()
				ft := &backendtest.FaultTransport{Fault: fault, Match: op.match, Times: 1}
				c := faultedClient(t, server, ft, clientTimeout(fault))
				err := op.run(c)
				if err != nil {
					if fault == backendtest.FaultNone {
						t.Fatalf("no fault, yet %s failed: %v", op.name, err)
					}
					return
				}
				if fault == backendtest.FaultNone {
					return
				}
				if ft.Failed() > 0 && ft.Matched() < 2 {
					t.Errorf("%s returned nil under %s without a retry (%d request)", op.name, fault, ft.Matched())
				}
			})
		}
	}
}
