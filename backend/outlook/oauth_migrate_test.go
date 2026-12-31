package outlook

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
)

// TestLegacyTokenFileName_UsesLegacySanitizer is a regression for a bug H4
// introduced: legacyTokenFileName reconstructs the pre-v0.6 unhashed token
// filename, which was necessarily written with whatever sanitizer existed
// at the time -- the old, collision-prone one. Computing it with the
// current SanitizeLabelForCache instead means GetLegacyTokenPath looks
// under a name nothing was ever written to for any account name holding a
// character outside [A-Za-z0-9_-], and the legacy-token fallback silently
// never finds a real legacy token.
func TestLegacyTokenFileName_UsesLegacySanitizer(t *testing.T) {
	accName := "corp.com"
	got := legacyTokenFileName(accName)
	want := fmt.Sprintf("outlook_token_%s.json", cfg_g.LegacySanitizeLabelForCache(accName))
	if got != want {
		t.Errorf("legacyTokenFileName(%q) = %q, want %q (the legacy-sanitized form)", accName, got, want)
	}
	if got == fmt.Sprintf("outlook_token_%s.json", cfg_g.SanitizeLabelForCache(accName)) {
		t.Fatalf("test fixture invalid: %q sanitizes the same both ways", accName)
	}
}

func TestGetTokenPathPreservesLegacyFile(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: tmpDir}}
	accName := "corp.com"

	oldPath := filepath.Join(tmpDir, legacyHashedTokenFileName(accName))
	tok := &Token{AccessToken: "old-scheme-token", Expiry: time.Now().Add(time.Hour)}
	if err := saveToken(oldPath, tok); err != nil {
		t.Fatalf("seeding old-scheme token: %v", err)
	}

	newPath, err := GetTokenPath(cfg, accName)
	if err != nil {
		t.Fatalf("GetTokenPath: %v", err)
	}
	if newPath == oldPath {
		t.Fatalf("test fixture invalid: %q sanitizes the same both ways", accName)
	}

	loaded, err := loadToken(oldPath)
	if err != nil {
		t.Fatalf("unexpected token change at %q: %v", newPath, err)
	}
	if loaded.AccessToken != "old-scheme-token" {
		t.Errorf("legacy token changed: got %q", loaded.AccessToken)
	}
	if _, statErr := os.Stat(newPath); !os.IsNotExist(statErr) {
		t.Errorf("unexpected token change at %v", statErr)
	}
	cfg.DryRun = true
	preview, err := newTokenSource(cfg, accName).Token()
	if err != nil || preview.AccessToken != tok.AccessToken {
		t.Fatalf("legacy preview failed: %v", err)
	}
	if files, listErr := os.ReadDir(tmpDir); listErr != nil || len(files) != 1 || files[0].Name() != filepath.Base(oldPath) {
		t.Fatalf("preview modified files: %v, %v", files, listErr)
	}
	cfg.DryRun = false
	actual, err := newTokenSource(cfg, accName).Token()
	if err != nil || actual.AccessToken != tok.AccessToken {
		t.Fatalf("legacy migration failed: %v", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatal(err)
	}
}

// TestTokenSource_LegacyFallback_SpecialCharacterAccountName exercises the
// full pre-v0.6 unhashed-scheme fallback (TestTokenSource_LegacyFallback in
// oauth_test.go) for an account name that actually needs the legacy
// sanitizer to be found -- "my_acc" in that test sanitizes identically both
// ways and so never exercised the bug legacyTokenFileName had.
func TestTokenSource_LegacyFallback_SpecialCharacterAccountName(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: tmpDir}}
	accName := "corp.com"

	legacyPath, err := GetLegacyTokenPath(cfg, accName)
	if err != nil {
		t.Fatal(err)
	}
	canonicalPath, err := GetTokenPath(cfg, accName)
	if err != nil {
		t.Fatal(err)
	}
	if legacyPath == canonicalPath {
		t.Fatalf("test fixture invalid: legacy and canonical paths coincide")
	}

	initialTok := &Token{
		AccessToken:  "legacy-access-token",
		RefreshToken: "legacy-refresh-token",
		Expiry:       time.Now().Add(1 * time.Hour),
	}
	if saveErr := saveToken(legacyPath, initialTok); saveErr != nil {
		t.Fatalf("saving legacy token: %v", saveErr)
	}

	ts := newTokenSource(cfg, accName)
	tok, err := ts.Token()
	if err != nil {
		t.Fatalf("Token() failed with fallback: %v", err)
	}
	if tok.AccessToken != "legacy-access-token" {
		t.Errorf("expected AccessToken %q, got %q", "legacy-access-token", tok.AccessToken)
	}
	if _, err := os.Stat(canonicalPath); err != nil {
		t.Errorf("expected canonical token file to be created: %v", err)
	}
}
