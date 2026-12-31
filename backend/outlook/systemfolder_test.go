package outlook

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/organize"
	"github.com/sarielhp/feral/report"
)

// strayFoldersClient is a German mailbox that also holds a Trash and a Spam
// some other program made. sent collects what is asked beyond the folders.
func strayFoldersClient(t *testing.T, spamFolder string) (c *client, sent *[]string) {
	t.Helper()
	sent = &[]string{}
	folders := map[string]string{
		"/me/mailFolders":              `{"value":[{"id":"t","displayName":"Trash"},{"id":"s","displayName":"Spam"},{"id":"del","displayName":"Gelöschte Elemente"},{"id":"junk","displayName":"Junk-E-Mail"}]}`,
		"/me/mailFolders/deleteditems": `{"id":"del","displayName":"Gelöschte Elemente"}`,
		"/me/mailFolders/junkemail":    `{"id":"junk","displayName":"Junk-E-Mail"}`,
	}
	return &client{
		config:  &cfg_g.Config{},
		account: cfg_acc.AccountConfig{Name: "test", SpamFolder: spamFolder},
		rep:     report.Discard(),
		client: &http.Client{Transport: mockTransport(func(req *http.Request) *http.Response {
			status, answer := http.StatusOK, folders[strings.TrimPrefix(req.URL.Path, "/v1.0")]
			if req.Method != http.MethodGet {
				answer = ""
			}
			if answer == "" {
				status, answer = http.StatusNotFound, `{"error":{"code":"ErrorItemNotFound"}}`
				if !strings.HasSuffix(req.URL.Path, "/mailFolders/archive") {
					body := ""
					if req.Body != nil {
						b, _ := io.ReadAll(req.Body)
						body = string(b)
					}
					*sent = append(*sent, req.Method+" "+req.URL.Path+" "+body)
					status, answer = http.StatusCreated, `{"id":"m2"}`
				}
				if strings.HasSuffix(req.URL.Path, "/messages") {
					status, answer = http.StatusOK, `{"value":[]}`
				}
			}
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(answer)), Request: req}
		})},
	}, sent
}

// Deletes went to any folder called Trash, though the mailbox's own was
// Deleted Items; in a mailbox in another language there was none to find.
func TestTrashAndSpamAreTheMailboxsOwn(t *testing.T) {
	c, sent := strayFoldersClient(t, "Junk Email")
	trash, err := organize.ResolveTrashTarget(c)
	if err != nil || trash.String() != "Gelöschte Elemente" {
		t.Errorf("trash = %q, %v; want the mailbox's own", trash, err)
	}
	if err := c.ReportSpam([]email.ID{"m"}, label.FromServer("Inbox")); err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], `"junk"`) {
		t.Errorf("spam was filed by %v; want a move to the junk folder", *sent)
	}
	if _, err := c.SystemFolder(label.RoleArchive); err == nil {
		t.Error("a mailbox with no archive has one")
	}
}

// spam_folder names a folder of the user's here, so nothing says which of the
// two is to be emptied for good.
func TestEmptySpamRefusesWhenTheSettingNamesAnotherFolder(t *testing.T) {
	c, sent := strayFoldersClient(t, "Spam")
	err := c.DeleteAllSpam()
	if err == nil || !strings.Contains(err.Error(), `"Spam"`) || !strings.Contains(err.Error(), "Junk-E-Mail") || len(*sent) != 0 {
		t.Errorf("err = %v, requests %v; want a refusal naming both folders", err, *sent)
	}
	c, sent = strayFoldersClient(t, "Junk Email")
	if err := c.DeleteAllSpam(); err != nil || len(*sent) != 1 || !strings.Contains((*sent)[0], "/junk/messages") {
		t.Errorf("err = %v, requests %v; want the junk folder listed", err, *sent)
	}
}
