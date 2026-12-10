package msg

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/message_info"
)

// message_info.ErrDamaged documents that a caller must rewrite a damaged log
// from its salvaged records before allowing any further append, because a
// record appended after undetected damage is unreachable on the next read and
// is lost permanently at the next compaction. If that rewrite fails, the
// salvaged map must not be treated as a clean, loaded index: the next append
// has to recover (or retry recovery) first, so the appended record survives a
// restart.
func TestRecoveryAppend(t *testing.T) {
	dir := t.TempDir()
	acc := cachedir.At(dir)
	binFile := binPath(dir)

	var buf bytes.Buffer
	if err := message_info.WriteOne(&buf, "good1", message_info.Compact{Date: 20260101}); err != nil {
		t.Fatalf("WriteOne: %v", err)
	}
	buf.WriteByte(0xFF) // damage after the salvaged record
	if err := os.WriteFile(binFile, buf.Bytes(), 0600); err != nil {
		t.Fatalf("seeding damaged index: %v", err)
	}

	// Trigger damage recovery while the directory is read-only, so the
	// truncation rewrite cannot succeed. Creating the temp file for the
	// rewrite must fail.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod dir read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	// The outcome of this first load (salvaged record or an error) is not
	// the invariant under test; what matters is that no later append lands
	// after the garbage.
	_, _ = GetInfo(acc, "good1")

	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("restoring dir permissions: %v", err)
	}

	// Storing a new message appends to the index. A fail-closed loader may
	// refuse once while it retries recovery, so allow one retry after a
	// load attempt; the invariant is that a successful Store persists.
	storeErr := Store(acc, "good2", []byte(sampleRaw), time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC))
	if storeErr != nil {
		_, _ = GetInfo(acc, "good1")
		storeErr = Store(acc, "good2", []byte(sampleRaw), time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC))
	}
	if storeErr != nil {
		t.Fatalf("Store after recovery became possible: %v", storeErr)
	}

	// Simulate a restart: the appended record must be reachable from disk.
	dirCaches.Delete(filepath.Clean(dir))
	if _, err := GetInfo(acc, "good2"); err != nil {
		t.Fatalf("record appended after a failed recovery rewrite was lost on reload: %v", err)
	}
	if _, err := GetInfo(acc, "good1"); err != nil {
		t.Errorf("the salvaged record was lost: %v", err)
	}
}
