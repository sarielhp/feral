package cfg_g

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A sync side's shared file is refused when damaged, as the loader refuses
// it (readSyncDoc): a whitelist.json that is a JSON object rather than the
// bare array every build writes is damaged -- the loader refuses it -- and
// must stop the sync instead of being merged and written back.
func TestSyncBadShape(t *testing.T) {
	ForbidConfigWrites(false)
	t.Cleanup(func() { ForbidConfigWrites(false) })
	m := newSyncMachine(t, `{"format":1,"accounts":[{"name":"work","type":"jmap"}]}`,
		map[string]string{"work": `{"format":1,"name":"work","type":"jmap"}`})
	m.put("accounts/work/whitelist.json", `["a@x.example"]`)

	syncDir := t.TempDir()
	writeBadShape := func(rel, content string) {
		t.Helper()
		p := filepath.Join(syncDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeBadShape("config.json", `{"format":1,"accounts":[{"name":"work","type":"jmap"}]}`)
	writeBadShape("accounts/work/whitelist.json", `{"entries":["b@x.example"]}`)

	liveBefore, _ := os.ReadFile(filepath.Join(m.dir, "accounts", "work", "whitelist.json"))
	_, err := SyncConfig(m.dir, syncDir, SyncOptions{})
	if err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("SyncConfig with an object-shaped whitelist.json in sync_dir = %v, want a refusal naming it damaged", err)
	}
	if got, _ := os.ReadFile(filepath.Join(m.dir, "accounts", "work", "whitelist.json")); string(got) != string(liveBefore) {
		t.Errorf("the live whitelist.json changed on a refused sync: %s", got)
	}
}
