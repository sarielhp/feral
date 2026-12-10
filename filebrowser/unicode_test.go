package filebrowser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/unicodetest"
)

// A long file name in any script is cut by cells and never inside a
// character: it was cut by bytes, so a Hebrew or Japanese name broke into
// invalid UTF-8 mid-letter. The names are invented (unicodetest).
func TestFileBrowser_LongNamesInAnyScriptStayWhole(t *testing.T) {
	dir := t.TempDir()
	for _, p := range unicodetest.People {
		name := strings.Repeat(p.Name+" ", 4) + ".txt"
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, w := range []int{50, 80} {
		m := NewFileSelector(dir, w, 60)
		screen := ansi.Strip(m.View())
		if !utf8.ValidString(screen) || strings.ContainsRune(screen, utf8.RuneError) {
			t.Fatalf("width %d: a name was cut inside a character:\n%s", w, screen)
		}
		for _, line := range strings.Split(screen, "\n") {
			// Devanagari has no agreed width: go-runewidth, lipgloss (which pads
			// the box) and terminals each count its vowel signs differently.
			if terminal.Cells(line) != ansi.StringWidth(line) {
				continue
			}
			if terminal.Cells(line) > w {
				t.Errorf("width %d: a line of %d cells: %q", w, terminal.Cells(line), line)
			}
		}
	}
}
