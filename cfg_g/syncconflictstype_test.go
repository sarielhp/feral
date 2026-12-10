package cfg_g

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The record of open conflicts is refused when damaged, not read as none
// (readSyncConflicts): a record whose "conflicts" is not the list the writer
// writes is damaged, and reading it as empty would drop the open conflict.
func TestSyncConflictsType(t *testing.T) {
	ForbidConfigWrites(false)
	t.Cleanup(func() { ForbidConfigWrites(false) })
	_, b, syncDir := openConflictOnLimit(t)
	damaged := `{"format":1,"conflicts":"oops"}`
	b.put(SyncBaseDir+"/"+SyncConflictsFile, damaged)
	_, err := SyncConfig(b.dir, syncDir, SyncOptions{})
	if err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("SyncConfig with a damaged conflicts record = %v, want a refusal naming it damaged", err)
	}
	if got, _ := os.ReadFile(filepath.Join(b.dir, SyncBaseDir, SyncConflictsFile)); string(got) != damaged {
		t.Errorf("the damaged conflicts record was overwritten: %s", got)
	}
}
