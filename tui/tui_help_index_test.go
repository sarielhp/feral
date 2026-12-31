package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_g"

	tea "github.com/charmbracelet/bubbletea"
)

// The help index (tui_help_index.go): it covers every named action with a
// group and a description, carries every key the old F1 pages listed, and
// ranks and runs what a search finds.

func TestHelpIndex_CoversEveryAction(t *testing.T) {
	m := helpModel(t)
	entries := m.helpEntries()
	named := map[string]helpEntry{}
	for _, e := range entries {
		if e.screen == "Messages" || e.screen == "Reading" {
			named[e.screen+"|"+e.runGroup+"|"+e.action] = e
		}
	}
	for _, g := range keyTable.Groups {
		screen := "Messages"
		if g.Name == groupMessage {
			screen = "Reading"
		}
		for _, b := range g.Bindings {
			checkActionIndexed(t, m, named[screen+"|"+g.Name+"|"+b.Action], g.Name, b.Action)
		}
	}
	// Every reserved key is indexed (on General), whatever its description.
	indexed := map[string]bool{}
	for _, e := range entries {
		for _, k := range e.keys {
			indexed[k] = true
		}
	}
	for k := range reservedKeys() {
		if !indexed[k] {
			t.Errorf("reserved key %q has no index entry", k)
		}
	}
}

// The s key copies a message (Gmail adds a label; Outlook makes a copy), so
// its help entry says copy, not save, and keeps the key.
func TestHelpIndex_SaveKeySaysCopy(t *testing.T) {
	m := helpModel(t)
	for _, e := range m.helpEntries() {
		if e.action != "save_to_folder" {
			continue
		}
		if e.desc != "Copy to folder/label" {
			t.Errorf("save_to_folder help desc = %q, want it to say Copy to folder/label", e.desc)
		}
		if !slices.Contains(e.keys, "s") {
			t.Errorf("save_to_folder keys = %v, want the s key kept", e.keys)
		}
		return
	}
	t.Fatal("no help entry for save_to_folder")
}

// checkActionIndexed holds one named action's index entry to its help
// info and its bound keys.
func checkActionIndexed(t *testing.T, m *tuiModel, e helpEntry, group, action string) {
	t.Helper()
	info, ok := actionHelpInfo(group, action)
	if !ok || info.group == "" || info.desc == "" {
		t.Errorf("%s.%s: no help group/description", group, action)
		return
	}
	if e.action == "" {
		t.Errorf("%s.%s: no index entry", group, action)
		return
	}
	if e.desc != info.desc || e.group != info.group {
		t.Errorf("%s.%s: entry is %q in %q, want %q in %q", group, action, e.desc, e.group, info.desc, info.group)
	}
	if want := m.keys().Keys(group, action); !slices.Equal(e.keys, want) {
		t.Errorf("%s.%s: entry keys %v, want the bound %v", group, action, e.keys, want)
	}
}

// Nothing the old F1 pages listed has disappeared: each screen still names
// the keys it named then (a combined row is now one entry per action, so
// the check is over raw keys per screen, plus the two cells that are not
// keys at all, "type" and "[RO]").
func TestHelpIndex_NothingListedBeforeDisappears(t *testing.T) {
	m := helpModel(t)
	entries := m.helpEntries()
	want := map[string][]string{
		"Messages": {"j", "k", "up", "down", "home", "end", "pgup", "pgdown", " ", "left", "right", "tab",
			"e", "w", "W", "c", "r", "g", "G", "b", "E", "H", "d", "z", "N", "x", "S", "U", "u", "B", "M", "X", "s",
			"f2", "o", "O", "t", "T", ";", "v", "a", "f5", "f6", "f7", "f8", "shift+left", "shift+right", "R", "L", "f", "F", "|"},
		"Reading": {"j", "k", "up", "down", "home", "end", "pgup", "pgdown", "left", "right", "/",
			"w", "E", "d", "S", "H", "i", "z", "N", "x", "B", "X", "U", "u", "s", "v", "a", "p", "P",
			"f2", "f4", "r", "g", "G", "b", "M", "f6", "f7", "f8", "shift+left", "shift+right", "esc"},
		"Compose":  {"y", "ctrl+y", "t", "c", "b", "s", "f4", "e", "tab", "a", "d", "v", "p", "P", "f5", "f6", "f3", "q", "esc", "ctrl+c", "x"},
		"Search":   {"/", "=", "~", "!", "ctrl+f", "+", "tab", "esc"},
		"Folders":  {"f", "F", "j", "k", "up", "down", "enter", "/", "f3", "f8", "L", "R", "f2"},
		"Contacts": {"f5", "up", "down", " ", "tab", "f6", "ctrl+n", "enter", "c", "l", "e", "esc"},
		"Tools":    {"m", "f4", "D", "C", "ctrl+d", "f9"},
		"General":  {"f1", "h", "?", "ctrl+q", "ctrl+c", "/", "esc", "q"},
	}
	cells := map[string]bool{}
	for _, e := range entries {
		cells[e.keyText] = true
	}
	for screen, keys := range want {
		have := map[string]bool{}
		for _, e := range entries {
			if e.screen == screen {
				for _, k := range e.keys {
					have[k] = true
				}
			}
		}
		for _, k := range keys {
			if !have[k] {
				t.Errorf("%s: key %q from the old help page is gone", screen, k)
			}
		}
	}
	for _, cell := range []string{"type", "[RO]", "m / Alt"} {
		if !cells[cell] {
			t.Errorf("key cell %q from the old help page is gone", cell)
		}
	}
}

func TestHelpIndex_SearchRanking(t *testing.T) {
	m := helpModel(t)
	entries := m.helpEntries()
	cases := []struct {
		query string
		check func(t *testing.T, hits []helpEntry)
	}{
		{"archive", func(t *testing.T, hits []helpEntry) {
			if len(hits) == 0 || hits[0].action != "archive" {
				t.Fatalf("archive: first hit is %+v", hits[:min(1, len(hits))])
			}
			for i, h := range hits {
				if h.action != "archive" {
					if i < 2 {
						t.Errorf("archive: hit %d is %q, want both archive entries before it", i, h.action)
					}
					break
				}
			}
		}},
		{"ARCHIVE", func(t *testing.T, hits []helpEntry) {
			if len(hits) == 0 || hits[0].action != "archive" {
				t.Errorf("ARCHIVE (case): first hit is not archive")
			}
		}},
		{"arch", func(t *testing.T, hits []helpEntry) {
			archiveAt, searchAt := -1, -1
			for i, h := range hits {
				if h.action == "archive" && archiveAt < 0 {
					archiveAt = i
				}
				if h.action == "search" && searchAt < 0 {
					searchAt = i
				}
			}
			if archiveAt < 0 || searchAt < 0 || archiveAt > searchAt {
				t.Errorf("arch: archive at %d, search at %d; word prefix must beat substring", archiveAt, searchAt)
			}
		}},
		{"snooze", func(t *testing.T, hits []helpEntry) {
			if len(hits) == 0 || hits[0].action != "snooze" {
				t.Errorf("snooze: first hit is not snooze")
			}
		}},
		{"ctrl+f", func(t *testing.T, hits []helpEntry) {
			if len(hits) == 0 {
				t.Fatal("ctrl+f: no hits")
			}
			for _, h := range hits {
				if h.action != "server_search" {
					t.Errorf("ctrl+f: hit %q is not server_search", h.action)
				}
			}
		}},
		{"f5", func(t *testing.T, hits []helpEntry) {
			if len(hits) == 0 || hits[0].action != "spam_menu" || hits[0].screen != "Messages" {
				t.Fatalf("f5: first hit is %+v, want the list's spam menu", hits[:min(1, len(hits))])
			}
			foundCompose := false
			for _, h := range hits {
				if h.screen == "Compose" {
					foundCompose = true
				}
			}
			if !foundCompose {
				t.Error("f5: the compose screen's F5 is not a hit")
			}
		}},
		{"save disk", func(t *testing.T, hits []helpEntry) {
			found := false
			for _, h := range hits {
				if strings.Contains(h.desc, "disk") {
					found = true
				}
			}
			if !found {
				t.Error("save disk: the save-to-disk entry is not a hit")
			}
		}},
		{"save spam", func(t *testing.T, hits []helpEntry) {
			for _, h := range hits {
				if strings.Contains(h.desc, "disk") {
					t.Error("save spam: every word must match, the disk entry has no spam")
				}
			}
		}},
		{"zzzz", func(t *testing.T, hits []helpEntry) {
			if len(hits) != 0 {
				t.Errorf("zzzz: %d hits, want none", len(hits))
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			tc.check(t, searchHelpEntries(entries, tc.query))
		})
	}
}

// Run from help, archive takes the path the E key takes -- after the
// confirm Enter now asks for: Enter alone archives nothing.
func TestHelp_RunFromHelpRunsArchive(t *testing.T) {
	m := twoMessageList(t)
	press(m, "?")
	press(m, "/")
	typeText(m, "archive")
	press(m, "enter")
	if m.helpConfirm == nil || !m.showHelp {
		t.Fatal("Enter on archive did not ask to confirm")
	}
	if len(m.emails) != 2 || len(m.pendingEmails) != 0 {
		t.Fatalf("the confirm alone archived: pending %v, %d rows", m.pendingEmails, len(m.emails))
	}
	press(m, "y")
	if m.showHelp {
		t.Fatal("help stayed open after running archive")
	}
	if m.pendingEmails["e0"] != pendingArchive || len(m.emails) != 1 {
		t.Fatalf("archive from help: pending %v, %d rows, want e0 pending archive and 1 row", m.pendingEmails, len(m.emails))
	}
}

// The same run on a read-only account changes nothing: the guard that
// refuses E refuses the copy help dispatches.
func TestHelp_RunFromHelpRespectsReadOnly(t *testing.T) {
	m := twoMessageList(t)
	cfg := &cfg_g.Config{}
	cfg.ReadOnly = true
	m.cfg = cfg
	press(m, "?")
	press(m, "/")
	typeText(m, "archive")
	press(m, "enter")
	press(m, "y") // confirm: the run now takes the E path, and its guard
	if m.showHelp {
		t.Fatal("help stayed open")
	}
	if len(m.emails) != 2 || len(m.pendingEmails) != 0 {
		t.Fatalf("read-only run changed the list: %d rows, pending %v", len(m.emails), m.pendingEmails)
	}
	assertReadOnlyNotice(t, m, "Simulated: would archive 1 message — nothing changed")

	// A refusing account refuses the same way, through its client.
	m2 := twoMessageList(t)
	m2.cfg = cfg
	press(m2, "?")
	typeText(m2, "archive") // typing starts the search without /
	press(m2, "enter")
	press(m2, "y")
	if len(m2.emails) != 2 || len(m2.pendingEmails) != 0 {
		t.Fatalf("read-only run (typed search) changed the list: %d rows, pending %v", len(m2.emails), m2.pendingEmails)
	}
}

// An action of the other screen does not run: help says where it runs and
// stays open, with nothing changed.
func TestHelp_RunFromHelpCannotRunOtherScreen(t *testing.T) {
	m := twoMessageList(t)
	press(m, "?") // opened on the list
	press(m, "/")
	typeText(m, "scroll_down")
	press(m, "enter") // the top hit scrolls a message: the Message screen's
	if !m.showHelp {
		t.Fatal("help closed on an action that cannot run here")
	}
	if !strings.Contains(m.View(), "runs on the Message screen") {
		t.Fatalf("no reason shown:\n%s", m.View())
	}
	if len(m.emails) != 2 || len(m.pendingEmails) != 0 || m.mode != modeIndex {
		t.Fatalf("the refused run changed something: %d rows, pending %v, mode %d", len(m.emails), m.pendingEmails, m.mode)
	}
}

// From a message, its own actions run: snooze opens its prompt,
// once the confirm is answered with y.
func TestHelp_RunFromHelpInMessage(t *testing.T) {
	m := twoMessageList(t)
	m.mode = modeDetail
	press(m, "?")
	typeText(m, "snooze")
	press(m, "enter")
	if !m.showHelp || m.inSnoozePrompt {
		t.Fatalf("Enter ran snooze at once: help %v, prompt %v", m.showHelp, m.inSnoozePrompt)
	}
	press(m, "y")
	if m.showHelp {
		t.Fatal("help stayed open after running snooze")
	}
	if !m.inSnoozePrompt {
		t.Fatal("snooze from help did not open the snooze prompt")
	}
}

// Ctrl+P opens help in search mode, through the keymap: remapping
// help_search moves the key that opens it.
func TestHelp_CtrlPOpensSearch(t *testing.T) {
	m := twoMessageList(t)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if !m.showHelp || !m.helpFind.typing || m.keyScreen() != scrHelpSearch {
		t.Fatalf("Ctrl+P: help %v typing %v screen %s, want search mode", m.showHelp, m.helpFind.typing, m.keyScreen())
	}
	typeText(m, "archive")
	if m.helpFind.text != "archive" || !strings.Contains(m.View(), "Archive email") {
		t.Fatalf("typed text did not filter:\n%s", m.View())
	}
	press(m, "esc")
	press(m, "esc")
	if m.showHelp {
		t.Fatal("Esc twice did not close the search help")
	}

	m.keyMap = rebound(t, `{"list": {"help_search": "ctrl+k"}, "message": {"help_search": "ctrl+k"}}`)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.showHelp {
		t.Fatal("Ctrl+P still opened help after help_search moved to Ctrl+K")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	if !m.showHelp || !m.helpFind.typing {
		t.Fatalf("Ctrl+K (remapped help_search): help %v typing %v", m.showHelp, m.helpFind.typing)
	}
}

// A remapped action shows its new key in the browse and in search.
func TestHelp_RemappedKeyShown(t *testing.T) {
	m := helpModel(t)
	m.width, m.height = 100, 40
	// A is the attachment finder's key now, so archive takes a free one.
	m.keyMap = rebound(t, `{"list": {"archive": "9"}}`)
	press(m, "?")
	for _, line := range strings.Split(stripANSI(m.View()), "\n") {
		if strings.Contains(line, "Archive email") {
			if fields := strings.Fields(line); !slices.Contains(fields, "9") {
				t.Errorf("archive row %q does not show the remapped 9", line)
			}
			return
		}
	}
	t.Fatal("the archive row is not in the browsed screen")
}

// Tab, Shift+Tab, < and > step between screens; Enter folds a group.
func TestHelp_TabStepsScreensAndGroupFolds(t *testing.T) {
	m := helpModel(t)
	m.width, m.height = 100, 40
	press(m, "?")
	if m.helpSection != sectionIndex("Messages") {
		t.Fatalf("opened on %d, want Messages", m.helpSection)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if m.helpSection != sectionIndex("Reading") {
		t.Fatalf("Tab landed on %d, want Reading", m.helpSection)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.helpSection != sectionIndex("Messages") {
		t.Fatalf("Shift+Tab landed on %d, want Messages", m.helpSection)
	}
	press(m, ">")
	if m.helpSection != sectionIndex("Reading") {
		t.Fatalf("> landed on %d, want Reading", m.helpSection)
	}
	press(m, "<")
	if m.helpSection != sectionIndex("Messages") {
		t.Fatalf("< landed on %d, want Messages", m.helpSection)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyHome}) // the first group header
	press(m, "enter")
	if !strings.Contains(m.View(), "▸ Navigation") || strings.Contains(m.View(), "Move down") {
		t.Fatalf("Enter did not fold Navigation:\n%s", m.View())
	}
	press(m, "enter")
	if !strings.Contains(m.View(), "▾ Navigation") || !strings.Contains(m.View(), "Move down") {
		t.Fatalf("Enter did not unfold Navigation:\n%s", m.View())
	}
}

// Typing a word -- no slash first -- filters across screens, and Esc
// clears then closes.
func TestHelp_TypingStartsTheSearch(t *testing.T) {
	m := helpModel(t)
	press(m, "?")
	typeText(m, "snooze")
	if !m.helpFind.typing || m.helpFind.text != "snooze" || m.keyScreen() != scrHelpSearch {
		t.Fatalf("typing: text %q typing %v screen %s", m.helpFind.text, m.helpFind.typing, m.keyScreen())
	}
	if !strings.Contains(m.View(), "[List]") {
		t.Fatalf("hits do not show their screen:\n%s", m.View())
	}
	press(m, "esc")
	if !m.showHelp || m.helpFind.active() {
		t.Fatal("Esc did not clear the search and stay")
	}
	press(m, "esc")
	if m.showHelp {
		t.Fatal("a second Esc did not close help")
	}
}

// Every screen, searched or folded or not, fits 60, 80 and 120 columns.
func TestHelp_ScreensFitWidths(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		for i := range helpScreens {
			m := helpModel(t)
			m.width, m.height = width, 30
			m.openHelp()
			m.helpSection = i
			m.helpCursor = firstHelpEntryLine(m.helpLines())
			checkHelpFits(t, width, m.View(), helpScreens[i].name)
		}
		// The searched help at this width.
		m := helpModel(t)
		m.width, m.height = width, 30
		m.openHelpSearch()
		typeText(m, "a")
		checkHelpFits(t, width, m.View(), "search")
		// A folded screen at this width.
		m = helpModel(t)
		m.width, m.height = width, 30
		m.openHelp()
		m.helpFolded = map[string]bool{"Messages|Navigation": true, "Messages|Spam": true}
		checkHelpFits(t, width, m.View(), "folded")
	}
}

func checkHelpFits(t *testing.T, width int, view, what string) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) > 30 {
		t.Errorf("%s at width %d: %d lines > 30", what, width, len(lines))
	}
	helpLinesFitWidth(t, what, width, 30, lines)
}
