package watcher

import (
	"testing"
	"time"
)

// A rename whose both ends already exist is refused before anything
// moves: an account rename refuses such a pair rather than destroying
// one side, and every step of it (including the file moves in
// moveIfPresent) errors when both exist. RenameAccount must do the
// same for the watermark: reporting success while deleting the source
// account's seen IDs loses them silently.
func TestRenameAccountRefusesWhenBothWatermarksExist(t *testing.T) {
	root := t.TempDir()
	state := &State{Accounts: map[string]Account{
		"old": {LastChecked: time.Unix(5, 0).UTC(), LastSeenIDs: []string{"a"}},
		"new": {LastChecked: time.Unix(6, 0).UTC(), LastSeenIDs: []string{"b"}},
	}}
	if err := state.Save(root); err != nil {
		t.Fatal(err)
	}

	if err := RenameAccount(root, "old", "new"); err == nil {
		t.Fatal("RenameAccount succeeded while both watermarks existed; want a refusal that leaves both untouched")
	}

	got, err := LoadState(root)
	if err != nil {
		t.Fatal(err)
	}
	if ids := got.Accounts["old"].LastSeenIDs; len(ids) != 1 || ids[0] != "a" {
		t.Errorf("old watermark after the refused rename = %v, want [a] untouched", ids)
	}
	if ids := got.Accounts["new"].LastSeenIDs; len(ids) != 1 || ids[0] != "b" {
		t.Errorf("new watermark after the refused rename = %v, want [b] untouched", ids)
	}
}
