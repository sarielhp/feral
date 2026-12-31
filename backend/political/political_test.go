package political

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
)

func testMessage(from, subject, contentType, body string) []byte {
	return []byte("From: " + from + "\r\n" +
		"To: recipient@example.com\r\n" +
		"Subject: " + subject + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: " + contentType + "\r\n" +
		"\r\n" + body)
}

func storeTestMessage(t *testing.T, account cachedir.Account, id email.ID, raw []byte) {
	t.Helper()
	if err := msg.Store(account, id, raw, time.Unix(1700000000, 0)); err != nil {
		t.Fatalf("msg.Store(%q): %v", id, err)
	}
}

func newTestAccount(t *testing.T) cachedir.Account {
	t.Helper()
	account := cachedir.ForAccount(t.TempDir(), "political-test")
	if err := os.MkdirAll(account.Path(), 0o755); err != nil {
		t.Fatalf("mkdir account cache: %v", err)
	}
	return account
}

func TestFilterIDs(t *testing.T) {
	account := newTestAccount(t)

	storeTestMessage(t, account, "political", testMessage(
		"Friends of Democracy <donations@winred.com>",
		"Support our candidate",
		"text/plain; charset=utf-8",
		"Contributions are not tax deductible. Paid for by Friends of Democracy.",
	))
	storeTestMessage(t, account, "ordinary", testMessage(
		"Friend <friend@example.com>",
		"Lunch tomorrow?",
		"text/plain; charset=utf-8",
		"Are you free for lunch tomorrow?",
	))
	storeTestMessage(t, account, "whitelisted", testMessage(
		"Donor <donor@actblue.com>",
		"Please donate",
		"text/plain; charset=utf-8",
		"Please donate through ActBlue today.",
	))
	storeTestMessage(t, account, "malformed", []byte("this is not a header line\r\n\r\nbody"))
	storeTestMessage(t, account, "html-only", testMessage(
		"Campaign <team@actblue.com>",
		"Donate now",
		"text/html; charset=utf-8",
		"<html><body><p>Please <b>give</b> via <a href=\"https://actblue.com\">ActBlue</a>.</p></body></html>",
	))
	storeTestMessage(t, account, "long-body", testMessage(
		"PAC <pac@example.com>",
		"Update",
		"text/plain; charset=utf-8",
		"Paid for by the Committee. "+strings.Repeat("ordinary text ", 1000),
	))

	ids := []email.ID{
		"political", "ordinary", "whitelisted", "missing", "malformed", "html-only", "long-body",
	}
	got := FilterIDs(account, ids, []string{"donor@actblue.com"})

	want := map[email.ID]bool{"political": true, "html-only": true, "long-body": true}
	for _, id := range got {
		if !want[id] {
			t.Errorf("FilterIDs returned unexpected ID %q", id)
		}
		delete(want, id)
	}
	for id := range want {
		t.Errorf("FilterIDs omitted political ID %q", id)
	}
}
