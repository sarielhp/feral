package email

import "testing"

// A divider is a line of at least four of the same separator characters: the
// ASCII check is a four-character line. Counting bytes instead makes the
// threshold depend on UTF-8 length, so two box-drawing characters (six
// bytes) count as a divider while two dashes do not.
func TestDividerBytes(t *testing.T) {
	if IsASCIIDivider("──") {
		t.Errorf("IsASCIIDivider(%q) = true, want false (two characters)", "──")
	}
	if IsASCIIDivider("───") {
		t.Errorf("IsASCIIDivider(%q) = true, want false (three characters)", "───")
	}
	if !IsASCIIDivider("────") {
		t.Errorf("IsASCIIDivider(%q) = false, want true (four characters)", "────")
	}
	if !IsASCIIDivider("----") || IsASCIIDivider("---") {
		t.Errorf("ASCII divider threshold changed: ----=%v ---=%v",
			IsASCIIDivider("----"), IsASCIIDivider("---"))
	}
}
