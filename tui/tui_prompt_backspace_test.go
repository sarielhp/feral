package tui

import "testing"

// The one-line instruction prompt for an LLM reply draft edits its
// text by runes, as the send-later prompt does: deleting the last
// character of a multibyte character (a Hebrew letter, an emoji)
// must remove that character, not one byte of it, leaving invalid
// UTF-8 in the instruction sent to the model.
func TestPromptBackspaceDeletesLastRune(t *testing.T) {
	m, _, _, _ := replyDraftFixture(t, "Drafted reply.", nil)
	press(m, "ctrl+r")
	if !m.inReplyDraftPrompt {
		t.Fatalf("Ctrl+R did not open the instruction prompt (err %v)", m.err)
	}
	m.replyDraftQuery = "שלום" // four Hebrew letters, two bytes each
	press(m, "backspace")
	if want := "שלו"; m.replyDraftQuery != want {
		t.Errorf("after one backspace the instruction is %q (% x), want %q: one byte was cut instead of one rune", m.replyDraftQuery, []byte(m.replyDraftQuery), want)
	}
}
