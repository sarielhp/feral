package outlook

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"
)

// nestedOnlyClient is a mailbox whose only Spam and Receipts are inside other
// folders. sent collects every request but the folder listings.
func nestedOnlyClient(t *testing.T) (c *client, sent *[]string) {
	t.Helper()
	sent = &[]string{}
	c = &client{
		config:  &cfg_g.Config{},
		account: cfg_acc.AccountConfig{Name: "test", SpamFolder: "Spam"},
		rep:     report.Discard(),
		client: &http.Client{Transport: mockTransport(func(req *http.Request) *http.Response {
			status, answer := http.StatusOK, `{"value":[]}`
			switch {
			case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/me/mailFolders"):
				answer = `{"value":[{"id":"in","displayName":"Inbox"},{"id":"junk","displayName":"Junk Email"},{"id":"res","displayName":"Research","childFolderCount":1},{"id":"fin","displayName":"Finance","childFolderCount":1}]}`
			case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/res/childFolders"):
				answer = `{"value":[{"id":"rs","displayName":"Spam"}]}`
			case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/fin/childFolders"):
				answer = `{"value":[{"id":"fr","displayName":"Receipts"}]}`
			case strings.HasSuffix(req.URL.Path, "/mailFolders/junkemail"):
				answer = `{"id":"junk","displayName":"Junk Email"}`
			case strings.HasSuffix(req.URL.Path, "/messages") && req.Method == http.MethodGet:
				*sent = append(*sent, req.Method+" "+req.URL.Path)
			default:
				*sent = append(*sent, req.Method+" "+req.URL.Path)
				status, answer = http.StatusCreated, `{"id":"new","displayName":"Receipts"}`
			}
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(answer)), Request: req}
		})},
	}
	return c, sent
}

// A folder was known by its own name as well as its path, so Finance/Receipts
// was taken for Receipts.
func TestNestedFolderNeverStandsInForATopLevelOne(t *testing.T) {
	acts := map[string]func(*client) error{
		"move": func(c *client) error {
			return c.MoveEmail([]email.ID{"m"}, label.FromServer("Inbox"), label.FromServer("Receipts"))
		},
		"upload": func(c *client) error {
			_, err := c.UploadRawEmail([]byte("Subject: x\r\n\r\ny"), label.FromServer("Receipts"))
			return err
		},
		"server rule":    func(c *client) error { return c.exportSingleRule(cfg_acc.Rule{Label: "Receipts"}, 0) },
		"delete a label": func(c *client) error { return c.DeleteLabel(label.FromServer("Receipts")) },
	}
	for name, act := range acts {
		t.Run(name, func(t *testing.T) {
			c, sent := nestedOnlyClient(t)
			backendtest.RefusesNestedNamesake(t, func() error { return act(c) }, sent)
		})
	}
}

// Asked for outright, the folder is made at the top. It used to be taken as
// already there.
func TestEnsureLabelExistsIgnoresANestedNamesake(t *testing.T) {
	c, sent := nestedOnlyClient(t)
	if err := c.EnsureLabelExists(label.FromServer("Receipts")); err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 1 || !strings.HasSuffix((*sent)[0], "POST /v1.0/me/mailFolders") {
		t.Errorf("requests = %v; want one top-level create", *sent)
	}
}

// Research/Spam was the spam folder when there was no other called Spam, and
// was emptied for good. The mailbox's own junk folder is what is emptied.
func TestEmptySpamIgnoresANestedNamesake(t *testing.T) {
	c, sent := nestedOnlyClient(t)
	if err := c.DeleteAllSpam(); err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "/junk/messages") {
		t.Errorf("requests = %v; want the junk folder's messages alone", *sent)
	}
}

// The inbox is asked for as "Inbox" whatever the mailbox's language calls it;
// Graph takes its well-known name for its ID.
func TestInboxIsFoundInAnyLanguage(t *testing.T) {
	c := &client{
		config: &cfg_g.Config{}, rep: report.Discard(),
		client: &http.Client{Transport: mockTransport(func(req *http.Request) *http.Response {
			answer := `{"value":[{"id":"in","displayName":"Posteingang"}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(answer)), Request: req}
		})},
	}
	if id, err := c.getFolderID("Inbox"); err != nil || id != "inbox" {
		t.Errorf("Inbox = %q, %v; want Graph's own name for it", id, err)
	}
}
