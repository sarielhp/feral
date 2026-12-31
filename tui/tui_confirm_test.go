package tui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
)

// d and S ask before a message goes to Trash or Spam: the dialog names the
// message and its sender, y files it away, n/Esc/Enter cancels, and an
// unrelated key leaves the question open.
func TestRemoveConfirm_AsksFirst(t *testing.T) {
	for _, tt := range []struct {
		key, verb, dest string
	}{
		{"d", "Delete this message?", "Trash"},
		{"S", "Mark this message as spam?", "Spam"},
	} {
		t.Run(tt.key, func(t *testing.T) {
			b := undoFixture(t, "jmap")
			moves := len(b.mock.MovedEmails)
			b.keys(tt.key)
			if b.m.removeConfirm == nil || b.m.drawnScreen() != scrRemoveConfirm {
				t.Fatalf("%s opened no dialog (screen %s)", tt.key, b.m.drawnScreen())
			}
			view := b.m.View()
			if !strings.Contains(view, tt.verb) || !strings.Contains(view, "Note 0") ||
				!strings.Contains(view, "From: S <s@undo.example>") {
				t.Errorf("the dialog does not name the action, sender and the message:\n%s", view)
			}
			b.keys(tt.key) // a second press is unrelated: the dialog stays open
			if b.m.removeConfirm == nil || len(b.mock.MovedEmails) != moves || len(b.m.emails) != 3 {
				t.Fatalf("a second %s acted or closed the dialog: dialog %v, moves %d, rows %d",
					tt.key, b.m.removeConfirm != nil, len(b.mock.MovedEmails)-moves, len(b.m.emails))
			}
			b.keys("n")
			if b.m.removeConfirm != nil || len(b.mock.MovedEmails) != moves || len(b.m.emails) != 3 {
				t.Fatalf("n did not cancel: dialog %v, moves %d, rows %d",
					b.m.removeConfirm != nil, len(b.mock.MovedEmails)-moves, len(b.m.emails))
			}
			b.keys(tt.key, "y")
			if b.m.removeConfirm != nil || len(b.m.emails) != 2 || b.m.findEmailByID("m1") != nil {
				t.Fatalf("y did not act: dialog %v, rows %d", b.m.removeConfirm != nil, len(b.m.emails))
			}
		})
	}
}

// The dialog acts on the message it named, not on whatever row the cursor
// sits on when it is answered, and on nothing once that message has gone.
func TestRemoveConfirm_ActsOnTheNamedMessage(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.keys("d")
	b.selectID(t, "m2")
	b.keys("y")
	if b.m.findEmailByID("m1") != nil || b.m.findEmailByID("m2") == nil {
		t.Fatalf("y deleted the row under the cursor, not the named message")
	}

	b.selectID(t, "m2")
	b.keys("d")
	b.m.removeEmailByID("m2")
	b.keys("y")
	if !b.m.showError || b.m.isPending("m2") {
		t.Errorf("a vanished message was acted on: error %v, pending %v", b.m.showError, b.m.isPending("m2"))
	}
}

// ;d and ;S count the tagged messages and act on them only after a yes.
func TestRemoveConfirm_Tagged(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.taggedIDs = map[email.ID]bool{"m1": true, "m2": true}
	b.keys(";", "S")
	if !strings.Contains(b.m.View(), "Mark 2 tagged messages as spam?") {
		t.Fatalf("the dialog does not count the tagged messages:\n%s", b.m.View())
	}
	b.keys("esc")
	if len(b.m.emails) != 3 || b.m.countTagged() != 2 {
		t.Fatalf("Esc acted: %d rows, %d tagged", len(b.m.emails), b.m.countTagged())
	}
	b.keys(";", "d", "y")
	if len(b.m.emails) != 1 || b.m.countTagged() != 0 {
		t.Fatalf("y did not delete the tagged messages: %d rows, %d tagged", len(b.m.emails), b.m.countTagged())
	}
}

// Under --read-only d refuses at once rather than asking about an action it
// will not take.
func TestRemoveConfirm_ReadOnlyRefusesFirst(t *testing.T) {
	b := undoFixture(t, "jmap")
	b.m.cfg.ReadOnly = true
	b.keys("d")
	if b.m.removeConfirm != nil || b.m.showError {
		t.Errorf("read-only d: dialog %v, error %v", b.m.removeConfirm != nil, b.m.showError)
	}
	assertReadOnlyNotice(t, b.m, "Simulated: would delete 1 message — nothing changed")
}
