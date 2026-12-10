package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/screener"
)

// When the screener folder cannot be resolved (listing the server's
// folders fails), openScreener falls back to the plain Screener name
// and must say so in the status line: on a role-folder account that
// fallback is the server's own folder, not feral's.
func TestScreener_FolderErrorStaysInStatus(t *testing.T) {
	m, mock, _ := screenerFixture(t)
	mock.CapabilitiesVal.FoldersHaveRoles = true
	mock.LabelItems = []cfg_acc.Item{{FullName: "Screener", Role: "screener"}}
	mock.FailOn = map[string]error{"GetLabelItems": errors.New("labels boom")}

	if _, err := screener.FolderNameFor(m.client); err == nil {
		t.Fatal("precondition: FolderNameFor should fail when listing folders fails")
	}
	_, _ = m.openScreener()
	if !strings.Contains(m.saveStatus, "Screener folder") {
		t.Errorf("saveStatus = %q, want the folder-resolution error reported", m.saveStatus)
	}
}
