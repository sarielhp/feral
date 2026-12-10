package msg

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
)

// Rekey carries a record with no body only when it holds the user's
// decision. A body that exists but cannot be read is not "no body": treating
// every read error as a missing body silently drops the message, and Rekey
// reports success with the message counted as neither carried nor dropped --
// so a caller that swaps in the rekeyed cache (the Outlook ID migration)
// loses a message it was told was carried successfully.
func TestRekeyUnreadable(t *testing.T) {
	fromDir := t.TempDir()
	toDir := t.TempDir()
	from := cachedir.At(fromDir)
	to := cachedir.At(toDir)
	mustStore(t, fromDir, "m1", time.Date(2025, 4, 4, 0, 0, 0, 0, time.UTC))
	eml := filepath.Join(fromDir, "messages", "2025", "04", "04", "m1.eml")
	if err := os.Remove(eml); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(eml, 0700); err != nil {
		t.Fatal(err)
	}
	rep, err := Rekey(from, to, map[email.ID]email.ID{"m1": "m2"})
	if err == nil {
		t.Fatalf("Rekey with an unreadable (not missing) body returned nil error, rep=%+v; it must fail instead of silently dropping the message", rep)
	}
}
