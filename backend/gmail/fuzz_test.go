package gmail

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func FuzzDecodeGmailRaw(f *testing.F) {
	f.Add([]byte{}, "")
	f.Add([]byte("Hello World"), "SGVsbG8gV29ybGQ")
	f.Add([]byte("héllo 世界"), "aMOpbGxvIOS4lueVjA")
	f.Add([]byte{0, 0xff, 0xfe, 0x01}, "AP/+AQ")
	f.Add([]byte("<<?>>"), "PDw_Pj4")
	f.Add([]byte("<<?>>"), "PDw/Pj4=")
	f.Add([]byte("Hello World"), "SGVsbG8g\n V29ybGQ\r\n=")
	f.Add([]byte{}, "!!!")
	f.Add([]byte{}, "abcde")

	f.Fuzz(func(t *testing.T, rawBytes []byte, rawStr string) {
		encoded := []string{
			base64.RawURLEncoding.EncodeToString(rawBytes),
			base64.URLEncoding.EncodeToString(rawBytes),
			base64.StdEncoding.EncodeToString(rawBytes),
		}
		for _, enc := range encoded {
			got, err := DecodeGmailRaw(enc)
			if err != nil {
				t.Fatalf("DecodeGmailRaw(%q) returned error: %v", enc, err)
			}
			if !bytes.Equal(got, rawBytes) {
				t.Fatalf("DecodeGmailRaw(%q) = %x, want %x", enc, got, rawBytes)
			}
			mid := len(enc) / 2
			wrapped := enc[:mid] + "\r\n \t" + enc[mid:]
			got, err = DecodeGmailRaw(wrapped)
			if err != nil {
				t.Fatalf("DecodeGmailRaw(%q) returned error: %v", wrapped, err)
			}
			if !bytes.Equal(got, rawBytes) {
				t.Fatalf("DecodeGmailRaw(%q) = %x, want %x", wrapped, got, rawBytes)
			}
		}

		// Arbitrary input must never panic.
		_, _ = DecodeGmailRaw(rawStr)
	})
}

func FuzzGmailNamespaceAndSystemLabel(f *testing.F) {
	seeds := []string{
		"INBOX", "[Gmail]/Spam", "[Gmail]/Trash", "[Gmail]/Drafts",
		"[Gmail]/Sent Mail", "[Google Mail]/Junk", "Junk", "[Gmail]",
		"[Gmail]/Custom", "  [GMAIL]/ALL MAIL  ", "", "Work/Receipts",
		"Bin", "Draft", "Sent", "Starred", "Important",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	allowed := map[string]bool{
		"INBOX": true, "SPAM": true, "TRASH": true, "DRAFT": true,
		"SENT": true, "STARRED": true, "IMPORTANT": true,
	}

	f.Fuzz(func(t *testing.T, name string) {
		if err := refuseGmailNamespace("[Gmail]/" + name); err == nil {
			t.Errorf("refuseGmailNamespace(%q) = nil, want error", "[Gmail]/"+name)
		}
		if err := refuseGmailNamespace("[Google Mail]/" + name); err == nil {
			t.Errorf("refuseGmailNamespace(%q) = nil, want error", "[Google Mail]/"+name)
		}

		if strings.EqualFold(strings.TrimSpace(name), "junk") {
			if id, ok := systemLabelID(name); ok {
				t.Errorf("systemLabelID(%q) = (%q, %v), want ok=false", name, id, ok)
			}
		}

		id, ok := systemLabelID(name)
		if !ok {
			return
		}
		if !allowed[id] {
			t.Errorf("systemLabelID(%q) = %q, not an allowed system label ID", name, id)
		}
		id2, ok2 := systemLabelID(strings.ToUpper(name))
		if !ok2 || id2 != id {
			t.Errorf("systemLabelID(%q) = (%q, %v), systemLabelID(%q) = (%q, %v)",
				name, id, ok, strings.ToUpper(name), id2, ok2)
		}
	})
}
