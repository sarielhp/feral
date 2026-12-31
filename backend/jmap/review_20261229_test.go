package jmap

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"

	"git.sr.ht/~rockorager/go-jmap"

	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

func TestReviewDec29NoSubmissionAnswer(t *testing.T) {
	err := submissionOutcome(&jmap.Response{})
	if !mailclient.OutcomeUnknown(err) {
		t.Fatalf("eligible to retry after missing submission answer: %v", err)
	}
}

func TestReviewDec29MailboxSnapshot(t *testing.T) {
	transport := mockTransport(func(req *http.Request) *http.Response {
		return fakeReply(req, 200, `{"sessionState":"s","methodResponses":[["Mailbox/get",{"accountId":"acc-1","state":"s","list":[{"id":"mb-inbox","name":"Inbox","role":"inbox"}]},"0"]]}`)
	})
	c := mailboxListTestClient(transport)
	if err := c.loadMailboxes(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 50 {
			if _, err := c.getMailboxID("Missing"); err == nil {
				t.Error("expected missing folder")
			}
		}
	})
	wg.Go(func() {
		for range 500 {
			if _, err := c.SystemFolder(label.RoleInbox); err != nil {
				t.Error(err)
				return
			}
		}
	})
	wg.Wait()
}

func TestReviewDec29MissingUpdate(t *testing.T) {
	c := chunkBatchClient(cachedir.At(t.TempDir()), secondChunkFailsTransport(`{"sessionState":"s","methodResponses":[["Email/set",{"accountId":"acc-1","updated":{"a":null}},"0"]]}`))
	if err := c.MoveEmail([]email.ID{"a", "b"}, label.FromServer("Inbox"), label.FromServer("Archive")); err == nil {
		t.Fatal("server acknowledged a, marked a and b successful")
	}
}

func TestReviewDec29StaleDraft(t *testing.T) {
	c, _ := sendServer(`{"methodResponses":[["Email/import",{"notCreated":{"import1":{"type":"alreadyExists","existingId":"current-2"}}},"0"]]}`, 0)
	tr := c.client.HttpClient.Transport
	var body string
	c.client.HttpClient.Transport = mockTransport(func(r *http.Request) *http.Response {
		if r.Body == nil {
			response, err := tr.RoundTrip(r)
			if err != nil {
				t.Error(err)
			}
			return response
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		if strings.Contains(string(data), "EmailSubmission/set") {
			body = string(data)
		}
		resp, err := tr.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	})
	err := c.SendEmail([]byte("Message-ID: <a@b>\r\nTo: you@example.org\r\nSubject: x\r\n\r\nrevised body\r\n"))
	if body != "" || err == nil || !strings.Contains(err.Error(), "no existing JMAP message matches") {
		t.Fatalf("existingId=current-2 but submitted first header match, err=%v, %s", err, body)
	}
}

func TestReviewDec29RefusedInSent(t *testing.T) {
	c, _ := sendServer(importCreated, 0)
	tr := c.client.HttpClient.Transport
	var imported, cleaned, staged, postSuccess bool
	c.client.HttpClient.Transport = mockTransport(func(r *http.Request) *http.Response {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		s := string(data)
		if strings.Contains(s, "Email/import") && strings.Contains(s, "mb-drafts") {
			staged = true
		}
		if strings.Contains(s, "onSuccessUpdateEmail") && strings.Contains(s, "mb-sent") {
			postSuccess = true
		}
		if strings.Contains(s, "Email/import") && strings.Contains(s, "mb-sent") {
			imported = true
		}
		if strings.Contains(s, "Email/set") {
			cleaned = true
		}
		if strings.Contains(s, "EmailSubmission/set") {
			return fakeReply(r, 200, `{"methodResponses":[["EmailSubmission/set",{"notCreated":{"sub1":{"type":"forbidden"}}},"0"]]}`)
		}
		resp, err := tr.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	})
	err := c.SendEmail([]byte("Message-ID: <a@b>\r\nTo: you@example.org\r\nSubject: x\r\n\r\nbody\r\n"))
	if !staged || !postSuccess || err == nil || (imported && !cleaned) {
		t.Fatalf("imported directly into Sent before refusal: %v", err)
	}
}

func TestReviewDec29RevisionSelection(t *testing.T) {
	const current = "Message-ID: <a@b>\r\nTo: new@example.org\r\nSubject: x\r\n\r\nrevised body\r\n"
	for _, prior := range []int{0, 1} {
		c, submitted := sendServer(importAlreadyExists, prior)
		delegate := c.client.HttpClient.Transport
		var checked, submittedBody string
		c.client.HttpClient.Transport = mockTransport(func(req *http.Request) *http.Response {
			if req.URL.Path == "/download/current" {
				return fakeReply(req, 200, current)
			}
			if req.Body != nil {
				data, err := io.ReadAll(req.Body)
				if err != nil {
					t.Fatal(err)
				}
				req.Body = io.NopCloser(bytes.NewReader(data))
				body := string(data)
				switch {
				case strings.Contains(body, "Email/query"):
					return fakeReply(req, 200, `{"methodResponses":[["Email/query",{"ids":["existing-1","current-2"]},"0"]]}`)
				case strings.Contains(body, "Email/get") && strings.Contains(body, "current-2"):
					return fakeReply(req, 200, `{"methodResponses":[["Email/get",{"list":[{"id":"current-2","blobId":"current"}]},"0"]]}`)
				case strings.Contains(body, "EmailSubmission/query"):
					checked = body
				case strings.Contains(body, "EmailSubmission/set"):
					submittedBody = body
				}
			}
			resp, err := delegate.RoundTrip(req)
			if err != nil {
				t.Error(err)
			}
			return resp
		})
		err := c.SendEmail([]byte(current))
		if err != nil || *submitted != 1-prior || !strings.Contains(checked, "current-2") {
			t.Fatalf("prior=%d checked %q submitted %d err %v", prior, checked, *submitted, err)
		}
		if prior == 0 && (!strings.Contains(submittedBody, "current-2") || !strings.Contains(submittedBody, "new@example.org")) {
			t.Fatalf("submitted wrong revision or envelope: %s", submittedBody)
		}
	}
}

func TestReviewDec29SpamIDChanged(t *testing.T) {
	c := chunkBatchClient(cachedir.At(t.TempDir()), nil)
	if _, err := c.SystemFolder(label.RoleSpam); err != nil {
		t.Fatal(err)
	}
	c.mailboxID = map[string]jmap.ID{"Spam": "different"}
	if _, err := c.spamFolderToEmpty(); err == nil {
		t.Fatal("accepted changed spam mailbox without reconfirmation")
	}
}

func TestReviewDec29RuleMemberships(t *testing.T) {
	var submitted string
	c := chunkBatchClient(cachedir.At(t.TempDir()), mockTransport(func(req *http.Request) *http.Response {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		submitted = string(body)
		return fakeReply(req, 200, `{"methodResponses":[["Email/set",{"updated":{"a":null}},"0"]]}`)
	}))
	candidates := map[email.ID]candidateInfo{"a": {rule: cfg_acc.Rule{Label: "Archive"}, source: "mb-inbox"}}
	memberships := map[string]map[string]bool{"a": {"mb-inbox": true, "mb-project": true}}
	remaining := c.applyRuleMoves([]email.ID{"a"}, candidates, memberships, nil)
	if len(remaining) != 0 || !strings.Contains(submitted, `"mailboxIds/mb-inbox":null`) || !strings.Contains(submitted, `"mailboxIds/mb-archive":true`) || strings.Contains(submitted, "mb-project") {
		t.Fatalf("remaining %v patch %s", remaining, submitted)
	}
}

func TestReviewDec29CaseDistinctRulePaths(t *testing.T) {
	c := chunkBatchClient(cachedir.At(t.TempDir()), nil)
	c.mailboxID = map[string]jmap.ID{"Work": "upper", "work": "lower", "work/Clients": "child"}
	if id, err := c.findMailboxID("work"); err != nil || id != "lower" {
		t.Fatalf("exact path got %q, %v", id, err)
	}
	if _, err := c.findMailboxID("WORK"); err == nil {
		t.Fatal("folded ambiguity was accepted")
	}
	for _, path := range []string{"work", "Work", "WORK", "WORK/New"} {
		if got := c.RewriteRuleLabelCasing(path); got != path {
			t.Errorf("rewrote %q to %q", path, got)
		}
	}
}
