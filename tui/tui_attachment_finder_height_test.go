package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
)

// When the visible entries exceed the window, renderAttFinder appends a
// "… N more" line that attFinderAvail never budgeted for. The content is
// then one line taller than the height, and the final lipgloss
// Height(m.height) render drops lines from the top -- the finder's title
// header (and a row) vanish exactly when the list is long enough to need
// scrolling.
func TestAttFinder_TitleNotCroppedWhenOverflowing(t *testing.T) {
	m, _ := attFinderModel(t)
	openFinder(t, m)
	f := m.attFinder
	f.entries = nil
	for i := range 50 {
		f.entries = append(f.entries, attFinderEntry{
			name: fmt.Sprintf("f%02d.txt", i), typ: "text/plain", size: i,
			sender: "s@x.example", fileDate: "Mon, 02 Jan 2023", msgID: "m",
		})
	}
	f.cursor = 0
	m.width, m.height = 80, 30
	view := m.View()
	if !strings.Contains(view, "Attachments") {
		t.Errorf("finder with 50 entries at height 30 lost its title header:\n%s",
			email.StripEscapeSequences(view))
	}
}
