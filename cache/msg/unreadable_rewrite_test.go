package msg

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
)

// An index that exists but cannot be read must stop a whole-index rewrite,
// never load as empty: ForgetAllEvidence rewrites message_info.bin from the
// map it loaded, so loading a read failure as an empty map destroys every
// record (including the user's overrides) on disk while reporting success.
func TestUnreadableRewrite(t *testing.T) {
	dir := t.TempDir()
	acc := cachedir.At(dir)
	mustStore(t, dir, "keepme", time.Date(2025, 4, 4, 0, 0, 0, 0, time.UTC))
	if err := SetOverride(acc, "keepme", OverrideSpam); err != nil {
		t.Fatalf("SetOverride: %v", err)
	}

	binFile := binPath(dir)
	// Write-only: the index cannot be read, but a rewrite (rename within the
	// writable directory) would succeed if the loader proceeded as empty.
	if err := os.Chmod(binFile, 0o200); err != nil {
		t.Fatalf("chmod index write-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(binFile, 0o600) })
	dirCaches.Delete(filepath.Clean(dir))

	err := ForgetAllEvidence(acc)
	if err == nil {
		t.Fatalf("ForgetAllEvidence on an unreadable index returned nil; it must fail closed instead of rewriting the index from an empty load")
	}

	if err := os.Chmod(binFile, 0o600); err != nil {
		t.Fatalf("restoring index permissions: %v", err)
	}
	dirCaches.Delete(filepath.Clean(dir))
	info, getErr := GetInfo(acc, "keepme")
	if getErr != nil {
		t.Fatalf("the record was destroyed by the failed rewrite: %v", getErr)
	}
	if info.Override != OverrideSpam {
		t.Errorf("the user's override was lost: %+v", info)
	}
}
