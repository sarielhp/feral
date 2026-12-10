package screener

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/fileformat"
)

func TestApprovedPathIsInTheAccountSettingsDirectory(t *testing.T) {
	dir := t.TempDir()
	got, err := ApprovedPath(dir, "work")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cfg_g.AccountDir(dir, "work"), cfg_g.ApprovedSendersFile); got != want {
		t.Errorf("ApprovedPath = %q, want %q", got, want)
	}
	// account rename moves the settings directory, and with it this file.
	if files := cfg_g.AccountFiles(dir, "work"); files[0] != filepath.Dir(got) {
		t.Errorf("approved senders are not under the directory a rename moves: %q vs %v", got, files)
	}
	if _, err := ApprovedPath("", "work"); !errors.Is(err, ErrNoConfigDir) {
		t.Errorf("ApprovedPath with no configuration directory = %v, want ErrNoConfigDir", err)
	}
}

func TestLoadApprovedMissingDamagedAndNewer(t *testing.T) {
	dir := t.TempDir()
	got, err := LoadApproved(filepath.Join(dir, cfg_g.ApprovedSendersFile))
	if err != nil || len(got) != 0 {
		t.Fatalf("a missing file = %v, %v; want an empty list", got, err)
	}

	writeFile(t, filepath.Join(dir, "ok.json"), `{"format":1,"approved_senders":["a@x.example","b@x.example"]}`)
	got, err = LoadApproved(filepath.Join(dir, "ok.json"))
	if err != nil || !slices.Equal(got, []string{"a@x.example", "b@x.example"}) {
		t.Errorf("a written list = %v, %v", got, err)
	}

	writeFile(t, filepath.Join(dir, "damaged.json"), `{"format":1,"approved_senders":[`)
	if _, err := LoadApproved(filepath.Join(dir, "damaged.json")); err == nil {
		t.Error("a damaged list loaded")
	}

	writeFile(t, filepath.Join(dir, "newer.json"), `{"format":99,"approved_senders":[]}`)
	var tooNew *fileformat.TooNewError
	if _, err := LoadApproved(filepath.Join(dir, "newer.json")); !errors.As(err, &tooNew) {
		t.Errorf("a list from a newer build = %v, want a TooNewError", err)
	}

	// A bare array is the wrong shape for this object-shaped file.
	writeFile(t, filepath.Join(dir, "bare.json"), `["a@x.example"]`)
	if _, err := LoadApproved(filepath.Join(dir, "bare.json")); err == nil {
		t.Error("a bare array loaded as approved senders")
	}
}

func TestLoadApprovedUnreadableIsAnError(t *testing.T) {
	// A directory where the file should be cannot be read as a list.
	dir := t.TempDir()
	path := filepath.Join(dir, cfg_g.ApprovedSendersFile)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadApproved(path); err == nil {
		t.Error("an unreadable path loaded as an empty list")
	}
}
