package tui

import (
	"strings"
	"testing"
)

// A remapped action shows its new key everywhere in help (AGENTS.md;
// literalHelpEntries: "an entry linked to a named action shows that
// action's bound keys"). The Tools entry for the menu action fetches
// the bound keys, but a static cell then overwrites the text with the
// defaults, so remapping menu to 9 still shows "m / Alt" there.
func TestToolsMenuHelpShowsBoundKey(t *testing.T) {
	m := helpModel(t)
	m.keyMap = rebound(t, `{"list": {"menu": "9"}}`)
	found := false
	for _, e := range m.helpEntries() {
		if e.screen != "Tools" || e.action != "menu" {
			continue
		}
		found = true
		if !strings.Contains(e.keyText, "9") {
			t.Errorf("Tools menu entry shows keyText %q, want the remapped key 9 (keys=%v)", e.keyText, e.keys)
		}
	}
	if !found {
		t.Fatal("no Tools menu entry in the help index")
	}
}
