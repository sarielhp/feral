package tui

import (
	"testing"

	"github.com/sarielhp/feral/email"
)

// ruleDefaultFolder pre-fills the form's folder with "the folder
// the message already sits in, when that is not the inbox". A
// search, virtual/Flagged or unified pseudo-view is not a folder
// the message sits in (the message sits in its real folder, the
// inbox for the unified view), so pre-filling its internal name
// ("%search:...", "%virtual:...", "All Inboxes") makes an unedited
// save file the new rule into that bogus label.
func TestRuleDefaultFolderEmptyForPseudoViews(t *testing.T) {
	em := &email.Email{ID: "x"}
	for _, view := range []string{"%search:invoice", "%virtual:Flagged", "All Inboxes", "%all:inbox"} {
		m := helpModel(t)
		m.currentF = view
		if got := m.ruleDefaultFolder(em); got != "" {
			t.Errorf("currentF=%q: default folder %q, want empty (a pseudo-view is not the folder the message sits in)", view, got)
		}
	}
}
