package contacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/fileformat"
)

func FuzzLoadBook(f *testing.F) {
	seeds := []string{
		`{"contacts":[],"updated":"2026-01-01T00:00:00Z"}`,
		`{"contacts":[{"id":"c1","name":"Ada","emails":["ada@example.com"]}]}`,
		`{"contacts":[],"alias_stamps":{"format":1,"entries":{}}}`,
		``,
		`{"contacts":`,
		`{"format":2}`,
		`{"format":99,"contacts":[]}`,
		`{"alias_stamps":{"format":2,"entries":{}}}`,
		`null`,
		`[]`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		dir := t.TempDir()
		path := filepath.Join(dir, "contacts.json")
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadBook(path)
		if !json.Valid(raw) && err == nil {
			t.Fatalf("LoadBook accepted invalid JSON %q", raw)
		}
		if parsedAliasStampsTooNew(raw) {
			var tooNew *fileformat.TooNewError
			if !errors.As(err, &tooNew) {
				t.Fatalf("LoadBook(%q) error = %v, want *fileformat.TooNewError", raw, err)
			}
		}
		after, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if !bytes.Equal(after, raw) {
			t.Fatalf("LoadBook modified the file: got %q, want %q", after, raw)
		}
	})
}

func parsedAliasStampsTooNew(raw []byte) bool {
	if !json.Valid(raw) {
		return false
	}
	var book Book
	if json.Unmarshal(raw, &book) != nil {
		return false
	}
	return book.AliasStamps != nil && book.AliasStamps.Format > AliasStampsFormat
}

func FuzzHarvestFromMessageStream(f *testing.F) {
	seeds := []struct {
		raw        string
		isSent     bool
		isArchived bool
	}{
		{raw: "From: alice@example.com\r\nTo: bob@example.com\r\nSubject: hi\r\n\r\nbody\r\n", isSent: false, isArchived: false},
		{raw: "From: Alice <alice@example.com>\r\nTo: Bob <bob@example.com>, Carol <carol@example.com>\r\n\r\nbody\r\n", isSent: true, isArchived: false},
		{raw: "From: =?UTF-8?Q?J=C3=B6rg?= <joerg@example.com>\r\nTo: =?ISO-8859-1?Q?Andr=E9?= <andre@example.com>\r\n\r\nbody\r\n", isSent: false, isArchived: true},
		{raw: "From: blocked@example.com\r\nTo: bob@example.com\r\n\r\nbody\r\n", isSent: false, isArchived: false},
		{raw: "From: broken\r\nTo: <<<not an address\r\n\r\n", isSent: true, isArchived: true},
		{raw: "bad header without colon\r\n\r\n", isSent: false, isArchived: false},
		{raw: "", isSent: false, isArchived: false},
	}
	for _, s := range seeds {
		f.Add([]byte(s.raw), s.isSent, s.isArchived)
	}
	f.Fuzz(func(_ *testing.T, rawMsg []byte, isSent, isArchived bool) {
		targets := make(map[string]*ScoredContact)
		_ = HarvestFromMessageStream(
			bytes.NewReader(rawMsg),
			isSent,
			isArchived,
			map[string]bool{"blocked@example.com": true},
			"fuzz",
			targets,
		)
	})
}
