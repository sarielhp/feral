package cfg_g

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/fileformat"
)

// A config.json in a newer format must be refused, never edited and rewritten
// by this build (AGENTS.md: every file is covered by a version and a newer
// one is refused; readers call fileformat.Check).
func TestCommitRenameFormat(t *testing.T) {
	ForbidConfigWrites(false)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := `{"format":99,"accounts":[{"name":"work","type":"jmap"}],"default_account":"work"}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	err := CommitAccountRename(path, "work", "office")
	var tooNew *fileformat.TooNewError
	if !errors.As(err, &tooNew) {
		t.Fatalf("CommitAccountRename on a format-99 config = %v, want a TooNewError refusal", err)
	}
	if got, _ := os.ReadFile(path); string(got) != content {
		t.Errorf("the newer-format config.json was rewritten:\n%s", got)
	}
}
