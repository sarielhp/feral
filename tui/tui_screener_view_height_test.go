package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
)

// The screener view header names the folder and how many messages and
// senders wait. When the group list overflows, the "… N more" line is
// drawn on top of the rows the height budget paid for, the view runs
// one line past the terminal height, and the fixed-height render crops
// the header off the top.
func TestScreener_ViewHeaderNotCroppedWhenOverflowing(t *testing.T) {
	m, _, _ := screenerFixture(t)
	var groups []screenerGroup
	for i := range 30 {
		id := email.ID(fmt.Sprint(i))
		groups = append(groups, screenerGroup{
			name: "S", addr: fmt.Sprintf("s%d@new.example", i),
			ids: []email.ID{id}, repID: id,
		})
	}
	m.screener = &screenerState{open: true, folder: "Screener", account: "Home", groups: groups}
	m.width, m.height = 80, 12

	view := m.View()
	if !strings.Contains(view, "Screener — Screener") {
		t.Errorf("view lost its header (folder name):\n%s", view)
	}
	if !strings.Contains(view, "30 waiting") {
		t.Errorf("view lost its waiting count:\n%s", view)
	}
}
