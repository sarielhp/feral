package cfg_g

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// Accounts merge by name, and names are matched ignoring case (Lookup,
// CheckNewAccountName, the save's own live-account check): "work" in the
// base and "Work" on disk are the one account, so a merge where each side
// changed that account differently must yield one merged account carrying
// both sides' changes, not one account per spelling.
func TestMergeAccountsByNameIgnoringCase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	base := []byte(`{"accounts":[{"name":"work","type":"jmap","spam_folder":"Base"}]}`)
	ours := []byte(`{"accounts":[{"name":"work","type":"jmap","spam_folder":"Ours"}]}`)
	theirs := []byte(`{"accounts":[{"name":"Work","type":"jmap","spam_folder":"Base","display_name":"Job"}]}`)

	merged, err := mergeSharedFile(path, base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	var top struct {
		Accounts []map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal(merged, &top); err != nil {
		t.Fatalf("merged config does not decode: %v (%s)", err, merged)
	}
	if len(top.Accounts) != 1 {
		t.Fatalf("merged accounts = %v, want the one account both sides changed", top.Accounts)
	}
	acc := top.Accounts[0]
	if name, _ := acc["name"].(string); !strings.EqualFold(name, "work") {
		t.Errorf("merged account name = %q, want work (in some case)", name)
	}
	if acc["spam_folder"] != "Ours" {
		t.Errorf("spam_folder = %v, want this run's %q kept", acc["spam_folder"], "Ours")
	}
	if acc["display_name"] != "Job" {
		t.Errorf("display_name = %v, want the other run's %q not lost", acc["display_name"], "Job")
	}
}
