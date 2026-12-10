package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// The save dialog writes through writeNewFile, whose contract is that a
// save never overwrites an earlier file: an existing name gets a _2, _3
// suffix. Quick save (S in the attachment list and viewer) instead joins
// the sender's filename onto the configured directory and os.WriteFile
// truncates whatever is there -- a second sender's report.pdf silently
// destroys the first save (or any unrelated file of that name already in
// the directory), with only a "Quick-saved to <same path>" status.
func TestQuickSaveAttachment_NeverOverwrites(t *testing.T) {
	m, _ := attFinderModel(t)
	dir := t.TempDir()
	dest := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(dest, []byte("sentinel"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := m.client.(*mailclient.MockMailClient).Cfg
	cfg.AttachmentSaveDir = dir
	m.cfg = cfg
	m.attachments = []email.Attachment{{
		Filename: "report.pdf", ContentType: "application/pdf", Data: []byte("newdata"),
	}}
	m.quickSaveAttachment(0)

	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "sentinel" {
		t.Errorf("quick save overwrote the existing file: dest holds %q, want %q preserved", got, "sentinel")
	}
	second, err := os.ReadFile(filepath.Join(dir, "report_2.pdf"))
	if err != nil {
		t.Errorf("quick save left no report_2.pdf beside the preserved file: %v", err)
	} else if string(second) != "newdata" {
		t.Errorf("report_2.pdf holds %q, want %q", second, "newdata")
	}
}
