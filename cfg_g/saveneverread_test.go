package cfg_g

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/fileformat"
)

// A shared file the load never read (here: an account whose whitelist
// config.json holds inline) must not be blindly overwritten at save: a
// newer-format file written underneath after the load must refuse the save
// and be left as it is (SaveConfigFile: a refusal -- a damaged file, one a
// newer build wrote -- writes nothing).
func TestSaveNeverRead(t *testing.T) {
	ForbidConfigWrites(false)
	t.Cleanup(func() { ForbidConfigWrites(false) })
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"accounts":[{"name":"work","type":"jmap","whitelist":["a@x.example"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	wlPath := filepath.Join(AccountDir(dir, "work"), "whitelist.json")
	if err := os.MkdirAll(filepath.Dir(wlPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wlPath, []byte(`["a@x.example"]`), 0o600); err != nil {
		t.Fatal(err)
	}
	fc, err := LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	// A newer build replaces the list file underneath this run.
	newer := `{"format":2,"entries":["b@x.example"]}`
	if err = os.WriteFile(wlPath, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	fc.SpamFolder = "Junk"
	err = SaveConfigFile(configPath, fc)
	var tooNew *fileformat.TooNewError
	if !errors.As(err, &tooNew) {
		t.Fatalf("SaveConfigFile over a newer whitelist.json = %v, want a TooNewError refusal", err)
	}
	if got, _ := os.ReadFile(wlPath); string(got) != newer {
		t.Errorf("the newer whitelist.json was overwritten: %s", got)
	}
}
