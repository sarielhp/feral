package cfg_g

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// damagedFile is the refusal for a shared file that does not parse. Like
// every other wrap in this package it must keep the underlying error in
// the chain (%w), so a caller can errors.As it back to the parse error
// (*json.SyntaxError here). Formatting it with %v keeps the text but
// breaks the chain.
func TestDamagedFileWrapsParseError(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"accounts":[{"name":"work","type":"gmail"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	accDir := filepath.Join(dir, "accounts", "work")
	if err := os.MkdirAll(accDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(accDir, "blacklist.json"), []byte(`{bad`), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := LoadConfigFile(configPath)
	if err == nil {
		t.Fatal("LoadConfigFile with a damaged blacklist.json: want error, got nil")
	}
	var synErr *json.SyntaxError
	if !errors.As(err, &synErr) {
		t.Fatalf("LoadConfigFile error %v does not wrap the *json.SyntaxError (errors.As failed)", err)
	}
}
