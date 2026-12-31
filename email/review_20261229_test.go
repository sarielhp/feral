package email

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestReviewDec29NestedDraft(t *testing.T) {
	raw := strings.Join([]string{
		"Subject: Nested draft",
		"MIME-Version: 1.0",
		"Content-Type: multipart/mixed; boundary=outer", "", "--outer",
		"Content-Type: multipart/alternative; boundary=inner", "", "--inner",
		"Content-Type: text/plain; charset=utf-8", "", "the actual body",
		"--inner", "Content-Type: text/html", "", "<p>the actual body</p>", "--inner--",
		"--outer", "Content-Type: text/plain; name=notes.txt", "Content-Disposition: attachment; filename=notes.txt", "", "attachment content", "--outer--", "",
	}, "\r\n")
	cm, err := ParseRFC822ToCompose([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(cm.Body) != "the actual body" {
		t.Fatalf("resumed body=%q, attachments=%d", cm.Body, len(cm.Attachments))
	}
	cm.Body = "edited"
	built, err := cm.Build()
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseRFC822ToCompose(built.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(again.Body) != "edited" || len(again.Attachments) != 1 || again.Attachments[0].Filename != "notes.txt" || string(again.Attachments[0].Data) != "attachment content" {
		t.Fatalf("reopened %q, files %+v", again.Body, again.Attachments)
	}
}

func TestReviewDec29PartialDraft(t *testing.T) {
	raw := strings.Join([]string{"Subject: draft", "MIME-Version: 1.0", "Content-Type: multipart/mixed; boundary=outer", "", "--outer", "Content-Type: text/plain", "", "actual body", "--outer", "Content-Disposition: attachment; filename=notes.txt", "Content-Type: application/octet-stream", "Content-Transfer-Encoding: base64", "", "%invalid%", "--outer--", ""}, "\r\n")
	cm, err := ParseRFC822ToCompose([]byte(raw))
	if err == nil && len(cm.Attachments) == 0 {
		t.Fatalf("draft lost its attachment without warning, body=%q", cm.Body)
	}
}

func TestReviewDec29DecodedDraftCap(t *testing.T) {
	data := strings.Repeat("abcdefgh", 9)
	encoded := base64.StdEncoding.EncodeToString([]byte(data))
	got, err := readDraftData(strings.NewReader(encoded), "base64", int64(len(data)))
	if err != nil || string(got) != data {
		t.Fatalf("read %d bytes: %v", len(got), err)
	}
	if _, err := readDraftData(strings.NewReader(encoded), "base64", int64(len(data)-1)); err == nil {
		t.Fatal("oversized attachment was not refused")
	}
}
