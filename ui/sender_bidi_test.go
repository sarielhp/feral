package ui

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
)

// The sender column must be cut in reading order and then put in visual
// order, as the subject column is (subjectCell) and as the TUI does for
// SenderColumn: a terminal that does not apply the bidirectional
// algorithm draws logical-order Hebrew/Arabic mirrored.
func TestSenderBidiSummary(t *testing.T) {
	for _, name := range []string{
		"שׁוֹשַׁנָּה בֶּן־דָּוִד",
		"سَلْمَى عَبْد اللَّطِيف",
	} {
		eml := email.Email{ID: "id1", FromRaw: name + " <a@b.example>", FromEmail: "a@b.example", Subject: "hi"}
		row := renderSummaryRow(io.Discard, eml, nil, summaryColumnsFor(120, false), true, false)
		if want := email.BidiDisplay(name); !strings.Contains(row, want) {
			t.Errorf("sender column for %q is not in visual order: row %q, want it to contain %q", name, row, want)
		}
		if strings.Contains(row, name) && email.BidiDisplay(name) != name {
			t.Errorf("sender column for %q still shows logical order: row %q", name, row)
		}
	}

	// A truncated right-to-left sender keeps its reading-order beginning:
	// cut to 7 cells first ("אבג דהו"), only then reorder ("והד גבא").
	long := "אבג דהו זחט כלמ נסט"
	eml := email.Email{ID: "id1", FromRaw: long + " <a@b.example>", FromEmail: "a@b.example", Subject: "hi"}
	cols := summaryColumns{showFolders: false, folder: 0, sender: 7, subject: 40, id: 8}
	row := renderSummaryRow(io.Discard, eml, nil, cols, true, false)
	if !strings.Contains(row, "והד גבא") {
		t.Errorf("truncated RTL sender row %q does not contain the reordered beginning %q", row, "והד גבא")
	}
}

// FormatFolderSummary's rows (renderEmailRow) must reorder a
// right-to-left sender after cutting it, like subjectCell and the TUI's
// renderSender do; logical order is drawn mirrored by a terminal that
// does not apply the bidirectional algorithm.
func TestSenderBidiFolder(t *testing.T) {
	hebrew := "שׁוֹשַׁנָּה בֶּן־דָּוִד"
	eml := email.Email{ID: "id1", FromRaw: hebrew + " <shoshana@il.example>", FromEmail: "shoshana@il.example", Subject: "hi"}

	var buf bytes.Buffer
	renderEmailRow(&buf, eml, true, 20, 40, 8, false)
	if want := email.BidiDisplay(hebrew); !strings.Contains(buf.String(), want) {
		t.Errorf("folder-summary sender column is not in visual order: row %q, want it to contain %q", buf.String(), want)
	}
	if strings.Contains(buf.String(), hebrew) {
		t.Errorf("folder-summary sender column still shows logical order: row %q", buf.String())
	}

	// Cutting comes first: a 7-cell column keeps the reading-order
	// beginning "אבג דהו", reordered to "והד גבא".
	long := "אבג דהו זחט כלמ נסט"
	eml.FromRaw = long + " <a@b.example>"
	buf.Reset()
	renderEmailRow(&buf, eml, true, 7, 40, 8, false)
	if !strings.Contains(buf.String(), "והד גבא") {
		t.Errorf("truncated RTL sender row %q does not contain the reordered beginning %q", buf.String(), "והד גבא")
	}
}
