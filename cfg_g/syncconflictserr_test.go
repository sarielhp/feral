package cfg_g

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readSyncConflicts refuses a damaged conflicts record, but when the
// record is syntactically invalid JSON it reports a different failure:
// the decode error is replaced by a generic "not a JSON object", so the
// actual parse error (and where the damage is) is lost. A valid JSON
// document that is not an object should get that message; a document
// that does not parse should carry the parse error.
func TestReadSyncConflictsCarriesParseError(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, SyncConflictsFile)
	if err := os.WriteFile(p, []byte(`{bad`), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := readSyncConflicts(dir)
	if err == nil {
		t.Fatal("readSyncConflicts with invalid JSON: want error, got nil")
	}
	if !strings.Contains(err.Error(), "invalid character") {
		t.Fatalf("error = %v; want it to carry the JSON parse error, not a generic shape complaint", err)
	}
}
