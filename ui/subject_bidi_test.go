package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
)

// TestSubjectCell_RightToLeft: the listings reversed each Hebrew run, numbers
// with it -- a price of 120 read 021, a meeting at 10:30 read 03:01 -- and cut
// the reversed text from the left, which is a right-to-left subject's end of
// reading kept and its beginning lost.
func TestSubjectCell_RightToLeft(t *testing.T) {
	cases := []struct{ name, subject, want string }{
		{"numbers keep their order", "מחיר 120 שקל", "לקש 120 ריחמ"},
		{"a time keeps its order", "פגישה ב-10:30", "10:30-ב השיגפ"},
		{"a cut keeps the beginning", "אבג דהו זחט", "והד גבא"},
		{"a tag stays first", "[SPAM] שלום עולם", "[SPAM] םלוע םולש"},
		{"left-to-right is untouched", "quarterly memo", "quarterly memo"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			width := 18
			if tc.name == "a cut keeps the beginning" {
				width = 7
			}
			got := subjectCell(tc.subject, width)
			if strings.TrimRight(got, " ") != tc.want {
				t.Errorf("subjectCell(%q, %d) = %q, want %q", tc.subject, width, got, tc.want)
			}
			if len([]rune(got)) != width {
				t.Errorf("subjectCell(%q, %d) is %d wide", tc.subject, width, len([]rune(got)))
			}
		})
	}
}

// TestLoadFolderEmail_KeepsTheSubjectAsWritten: the listings reversed Hebrew
// runs into the loaded message itself, so `last --json` handed a script the
// subject in display order.
func TestLoadFolderEmail_KeepsTheSubjectAsWritten(t *testing.T) {
	dir := t.TempDir()
	raw := "From: a@example.com\r\nSubject: =?UTF-8?B?" + "157Xl9eZ16ggMTIw" + "?=\r\n\r\nbody\r\n"
	if err := msg.Store(cachedir.At(dir), "m1", []byte(raw), time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := loadFolderEmail(cachedir.At(dir), "m1", nil, false, nil, false).Subject; got != "מחיר 120" {
		t.Errorf("Subject = %q, want it as written, %q", got, "מחיר 120")
	}
}
