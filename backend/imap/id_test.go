package imap

import (
	"path/filepath"
	"strings"
	"testing"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/sarielhp/feral/email"
)

// The encoding must round-trip any folder name the server can report:
// the delimiter, dots, slashes, spaces and non-ASCII alike, because
// each is a folder feral will list and fetch from.
func TestIDRoundTripAwkwardFolders(t *testing.T) {
	folders := []string{
		"INBOX",
		"Projects/Slack",
		"Projects.Slack",
		"a.b.c",
		"with spaces/and dots.",
		"trailing space ",
		"עבודה/חופשה",
		"דואר נכנס",
		"📁 work/archive",
		"imap1.fake.1.1",
		"INBOX.Sent Items",
		"a/b/c/d/e",
	}
	for _, folder := range folders {
		t.Run(folder, func(t *testing.T) {
			id, err := mintID(folder, 4242, 99)
			if err != nil {
				t.Fatalf("mintID(%q) = %v", folder, err)
			}
			if strings.ContainsAny(string(id), "/\\:*?\"<>| \t") {
				t.Errorf("ID %q contains a byte a cache filename cannot hold", id)
			}
			if filepath.Base(string(id)) != string(id) {
				t.Errorf("ID %q is not a single filename component", id)
			}
			if len(string(id))+len(".eml") > 255 {
				t.Errorf("ID %q plus .eml exceeds a filename", id)
			}
			ref, err := parseID(id)
			if err != nil {
				t.Fatalf("parseID(%q) = %v", id, err)
			}
			if ref.folder != folder || ref.uidValidity != 4242 || ref.uid != 99 {
				t.Errorf("round trip = %+v, want folder %q validity 4242 uid 99", ref, folder)
			}
		})
	}
}

// Distinct folders, validities and UIDs must mint distinct IDs, and an
// ID with any field tampered with must decode to that tampered ref --
// never silently to another message's.
func TestIDDistinctPerField(t *testing.T) {
	base, err := mintID("INBOX", 7, 3)
	if err != nil {
		t.Fatal(err)
	}
	variants := []email.ID{base}
	for _, tc := range []struct {
		folder    string
		validity  uint32
		uid       goimap.UID
		wantOther bool
	}{
		{"INBOX", 8, 3, true},
		{"INBOX", 7, 4, true},
		{"Archive", 7, 3, true},
		{"INBOX", 7, 3, false},
	} {
		id, err := mintID(tc.folder, tc.validity, tc.uid)
		if err != nil {
			t.Fatal(err)
		}
		if tc.wantOther && id == base {
			t.Errorf("mintID(%q,%d,%d) = base ID %q", tc.folder, tc.validity, tc.uid, id)
		}
		variants = append(variants, id)
	}
	seen := make(map[email.ID]bool)
	for _, id := range variants {
		if seen[id] && id != base {
			t.Errorf("duplicate ID minted: %q", id)
		}
		seen[id] = true
	}
}

func TestParseIDRejectsTamperedAndForeign(t *testing.T) {
	valid, err := mintID("INBOX", 7, 3)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(string(valid), ".")
	tests := []struct {
		name string
		id   string
	}{
		{"empty", ""},
		{"prefix only", "imap1"},
		{"foreign prefix", "imap2." + parts[1] + ".7.3"},
		{"plain uid", "3"},
		{"padded base64", parts[0] + "." + parts[1] + "=.7.3"},
		{"bad base64", "imap1.!!!.7.3"},
		{"empty folder field", "imap1..7.3"},
		{"missing uid", "imap1." + parts[1] + ".7"},
		{"extra field", string(valid) + ".extra"},
		{"leading zero validity", "imap1." + parts[1] + ".07.3"},
		{"leading zero uid", "imap1." + parts[1] + ".7.03"},
		{"zero uid", "imap1." + parts[1] + ".7.0"},
		{"signed uid", "imap1." + parts[1] + ".7.+3"},
		{"non numeric uid", "imap1." + parts[1] + ".7.x"},
		{"validity overflow", "imap1." + parts[1] + ".99999999999999999999.3"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if ref, err := parseID(email.ID(tc.id)); err == nil {
				t.Errorf("parseID(%q) = %+v, want an error", tc.id, ref)
			}
		})
	}
}

func TestMintIDRejectsUnusable(t *testing.T) {
	if _, err := mintID("", 1, 1); err == nil {
		t.Error("mintID with an empty folder succeeded")
	}
	if _, err := mintID("INBOX", 1, 0); err == nil {
		t.Error("mintID with UID 0 succeeded")
	}
	long := strings.Repeat("x", 200)
	if _, err := mintID(long, 1, 1); err == nil {
		t.Error("mintID for a 200-byte folder succeeded; its .eml filename would not fit")
	}
}
