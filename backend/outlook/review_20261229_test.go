package outlook

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"
)

func TestReviewDec29RemoteRules(t *testing.T) {
	deleted := false
	c := outlookTestClient(mockTransport(func(req *http.Request) *http.Response {
		if req.Method == "DELETE" {
			deleted = true
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"value":[{"id":"r1","displayName":"mail_cli_rule_1"}]}`))}
	}))
	c.rep = report.Discard()
	c.config.Rules = []cfg_acc.Rule{{List: "list.example.org", Label: "Archive"}}
	err := c.ExportRules()
	if deleted {
		t.Fatalf("only local-only rules, attempted remote delete, err=%v", err)
	}
}

func TestReviewDec29MoveNeedsEntity(t *testing.T) {
	c := outlookTestClient(mockTransport(func(_ *http.Request) *http.Response {
		return &http.Response{StatusCode: http.StatusCreated, Body: http.NoBody}
	}))
	if id, err := c.moveSingleEmail("old", "dest"); err == nil || id != "" {
		t.Fatalf("empty 201 returned %s, %v", id, err)
	}
	for _, status := range []int{http.StatusAccepted, http.StatusNoContent} {
		if err := decodeGraphAnswer(&http.Response{StatusCode: status, Body: http.NoBody}, "no content", nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReviewDec29RenameParent(t *testing.T) {
	c := outlookTestClient(mockTransport(func(_ *http.Request) *http.Response {
		t.Fatal("cross-parent rename made a request")
		return nil
	}))
	if err := c.RenameLabel(label.FromServer("A/Old"), label.FromServer("B/New")); err == nil {
		t.Fatal("accepted unsupported parent change")
	}
}

func TestReviewDec29StageRemoteRules(t *testing.T) {
	var posts, deletes int
	c := outlookTestClient(mockTransport(func(req *http.Request) *http.Response {
		code, body := 200, `{"value":[{"id":"old","displayName":"mail_cli_rule_1"}]}`
		switch req.Method {
		case http.MethodPost:
			posts++
			code, body = 201, `{"id":"new"}`
			if posts == 2 {
				code = 403
			}
		case http.MethodDelete:
			if !strings.HasSuffix(req.URL.Path, "/messagerules/new") {
				t.Fatalf("unexpected deletion %s", req.URL.Path)
			}
			deletes++
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
	}))
	c.rep = report.Discard()
	c.cachedFolders = map[string]string{"archive": "folder"}
	c.config.ForceLearn = true
	c.config.Rules = []cfg_acc.Rule{{Sender: "private", Label: "Archive", Internal: true}, {Sender: "a", Label: "Archive"}, {Sender: "b", Label: "Archive"}}
	if err := c.ExportRules(); err == nil || deletes != 1 || posts != 2 {
		t.Fatalf("posts %d deletes %d err %v", posts, deletes, err)
	}
}
