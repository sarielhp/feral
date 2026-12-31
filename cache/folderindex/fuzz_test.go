package folderindex

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
)

func fuzzWriteIndexFiles(dir, folder string, base, deltas []byte) bool {
	basePath := idsPath(dir, folder)
	if err := os.MkdirAll(filepath.Dir(basePath), 0700); err != nil {
		return false
	}
	if err := os.WriteFile(basePath, base, 0600); err != nil {
		return false
	}
	if err := os.WriteFile(deltasPath(dir, folder), deltas, 0600); err != nil {
		return false
	}
	return true
}

func fuzzHasID(ids []email.ID, want email.ID) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func fuzzHasDuplicateIDs(ids []email.ID) bool {
	seen := make(map[email.ID]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			return true
		}
		seen[id] = true
	}
	return false
}

// fuzzDeltasHasOverlongLine reports whether a deltas line approaches the
// bufio.Scanner token limit readDeltas works under. Past that limit IDs
// fails closed with the scanner error, which is the documented behaviour
// for a deltas file it cannot scan, rather than a lost base entry.
func fuzzDeltasHasOverlongLine(deltas []byte) bool {
	for _, line := range strings.Split(string(deltas), "\n") {
		if len(line) > bufio.MaxScanTokenSize-4096 {
			return true
		}
	}
	return false
}

func fuzzParseIDs(text string) []email.ID {
	parts := strings.FieldsFunc(text, func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	})
	ids := make([]email.ID, 0, len(parts))
	for _, part := range parts {
		ids = append(ids, email.ID(part))
	}
	return ids
}

// FuzzFolderIndexCorruptFiles writes a fuzzed base index and deltas file
// where folderindex keeps them: a corrupt base must fail closed, and a
// base that parses must survive into IDs. Nothing may panic.
func FuzzFolderIndexCorruptFiles(f *testing.F) {
	f.Add([]byte(`["m1","m2"]`), []byte("\"m3\"\n"), "INBOX", "m2")
	f.Add([]byte(`[]`), []byte{}, "Archive", "m1")
	f.Add([]byte(`not json`), []byte("garbage\n\"m9\"\n"), "INBOX", "m9")
	f.Add([]byte{}, []byte{}, "", "")
	f.Add([]byte(`null`), []byte{}, "Spam", "x")
	f.Add([]byte(`["m1","m1",""]`), []byte("\"m1\"\n"), "inbox", "m1")
	f.Add([]byte(`{"a":1}`), []byte{}, "INBOX", "m1")
	f.Add([]byte(`["m1"]`), []byte{}, "Projects/2026", "m1")
	f.Fuzz(func(t *testing.T, base []byte, deltas []byte, folder string, id string) {
		dir := t.TempDir()
		acct := cachedir.At(dir)
		if !fuzzWriteIndexFiles(dir, folder, base, deltas) {
			return
		}
		ids, err := IDs(acct, folder)
		_, _ = Folders(acct)
		_ = FindKeyForID(acct, email.ID(id))
		var parsed []email.ID
		if uErr := json.Unmarshal(base, &parsed); uErr != nil {
			if len(base) > 0 && err == nil {
				t.Fatalf("corrupt base index: IDs succeeded with %d ids, want error", len(ids))
			}
			return
		}
		if err != nil {
			if fuzzDeltasHasOverlongLine(deltas) {
				return
			}
			t.Fatalf("valid base index: IDs failed: %v", err)
		}
		for _, want := range distinct(parsed) {
			if want == "" {
				continue
			}
			if !fuzzHasID(ids, want) {
				t.Fatalf("valid base id (%d bytes) missing from %d IDs", len(want), len(ids))
			}
		}
	})
}

// FuzzFolderIndexKeyAndServerName holds the folder-key helpers to their
// determinism promise and runs a replace/append/remove round trip on a
// fuzzed folder name without ever duplicating an ID or panicking.
func FuzzFolderIndexKeyAndServerName(f *testing.F) {
	f.Add("INBOX", "Archive", "m1,m2,m1")
	f.Add("Inbox", "INBOX", "a b a")
	f.Add("Projects/2026", "Projects", "x,y")
	f.Add("", "", "")
	f.Add("Spam", "Trash", "")
	f.Add("  ", "INBOX", "m1")
	f.Add("INBOX", "Archive", "")
	f.Add("日本", "INBOX", "m1,m1")
	f.Fuzz(func(t *testing.T, folder string, other string, idsText string) {
		firstKey := Key(folder)
		secondKey := Key(folder)
		if firstKey != secondKey {
			t.Fatalf("Key(%q) is not deterministic: %q != %q", folder, firstKey, secondKey)
		}
		if !SameFolder(folder, folder) {
			t.Fatalf("SameFolder(%q, %q) is false", folder, folder)
		}
		_ = ServerName([]string{folder, other}, Key(folder))
		dir := t.TempDir()
		acct := cachedir.At(dir)
		ids := fuzzParseIDs(idsText)
		_ = ReplaceAll(acct, folder, ids)
		_ = AppendBatch(acct, folder, ids)
		_ = RemoveBatch(acct, folder, ids)
		got, err := IDs(acct, folder)
		if err != nil {
			return
		}
		if fuzzHasDuplicateIDs(got) {
			t.Fatalf("IDs returned %d ids with a duplicate", len(got))
		}
	})
}
