package ui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/terminal"
)

func TestFormatLabelTree(t *testing.T) {
	items := []label.Item{
		{Name: "Inbox", FullName: "Inbox", MessagesTotal: 10, MessagesUnread: 2, IsLabel: true},
		{Name: "Work", FullName: "Work", MessagesTotal: 5, MessagesUnread: 0, IsLabel: true},
		{Name: "Projects", FullName: "Work/Projects", MessagesTotal: 3, MessagesUnread: 1, IsLabel: true},
	}

	var buf bytes.Buffer
	FormatLabelTree(&buf, "TEST LABELS", items, false)
	out := buf.String()

	if !strings.Contains(out, "TEST LABELS") {
		t.Errorf("expected header in output, got:\n%s", out)
	}
	if !strings.Contains(out, "Inbox") {
		t.Errorf("expected Inbox in output, got:\n%s", out)
	}
	if !strings.Contains(out, "Work") {
		t.Errorf("expected Work in output, got:\n%s", out)
	}
}

func TestFormatLabelTree_Empty(t *testing.T) {
	var buf bytes.Buffer
	FormatLabelTree(&buf, "EMPTY", nil, false)
	out := buf.String()

	if !strings.Contains(out, "No labels/folders found") {
		t.Errorf("expected empty message, got:\n%s", out)
	}
}

// The counts line up after a folder name in any script, and the title is
// centred by cells.
func TestFormatLabelListing_AlignsCountsInAnyScript(t *testing.T) {
	var buf bytes.Buffer
	items := []label.Item{
		{Name: "INBOX", IsSystem: true},
		{Name: "דואר נכנס", IsSystem: true},
		{Name: "受信トレイ", IsSystem: true},
	}
	FormatLabelListing(&buf, "gmail", items, false)
	cols := map[int]bool{}
	for _, line := range strings.Split(buf.String(), "\n") {
		if i := strings.Index(line, "[Total:"); i >= 0 {
			cols[terminal.Cells(line[:i])] = true
		}
	}
	if len(cols) != 1 {
		t.Fatalf("[Total: at cells %v; want one column:\n%s", cols, buf.String())
	}
	if got := terminal.Cells(centreTitle("受信トレイ")); got != 70 {
		t.Errorf("centred title is %d cells, want 70", got)
	}
}
