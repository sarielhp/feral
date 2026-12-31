package tui

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// Every description of every screen can be scrolled into view at every
// width: a description cut at the frame would never be shown whole.
func TestHelp_EveryDescriptionIsReachable(t *testing.T) {
	t.Parallel()
	byScreen := map[string][]string{}
	for _, e := range helpModel(t).helpEntries() {
		byScreen[e.screen] = append(byScreen[e.screen], e.desc)
	}
	widths := []int{120}
	for w := 80; w <= 100; w += 2 {
		widths = append(widths, w)
	}
	for _, width := range widths {
		t.Run(fmt.Sprintf("w%d", width), func(t *testing.T) {
			t.Parallel()
			m := helpModel(t)
			m.width, m.height, m.showHelp = width, 40, true
			for i, scr := range helpScreens {
				m.helpSection = i
				bound := helpScrollBound(m)
				var seen strings.Builder
				for m.helpScroll = 0; m.helpScroll <= bound; m.helpScroll++ {
					seen.WriteString(stripANSI(m.View()))
				}
				shown := seen.String()
				for _, desc := range byScreen[scr.name] {
					if !strings.Contains(shown, desc) {
						t.Errorf("%dx40 %s: %q never shown", width, scr.name, desc)
					}
				}
			}
		})
	}
}

// On a short terminal the section menu scrolls to keep its cursor in view.
func TestHelp_MenuCursorStaysVisible(t *testing.T) {
	m := helpModel(t)
	m.width, m.height = 80, 10
	m.showHelp, m.helpSection = true, -1
	last := helpScreens[len(helpScreens)-1].name
	m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	if !strings.Contains(m.View(), last) {
		t.Fatalf("End selected %s, which is not on screen", last)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyHome})
	for range helpScreens[1:] {
		m.Update(tea.KeyMsg{Type: tea.KeyDown})
		if name := helpScreens[m.helpCursor].name; !strings.Contains(m.View(), name) {
			t.Fatalf("cursor on %s, which is not on screen", name)
		}
	}
}

// Back from a page, the menu's cursor is on the page just left; ← on the
// menu closes help, as its hint says.
func TestHelp_MenuReturnAndLeft(t *testing.T) {
	m := helpModel(t)
	m.showHelp, m.helpSection = true, -1
	press(m, "4")
	if m.helpSection != 3 {
		t.Fatalf("4 opened section %d", m.helpSection)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.helpSection != -1 || m.helpCursor != 3 {
		t.Fatalf("back to menu: section %d cursor %d, want -1 and 3", m.helpSection, m.helpCursor)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.showHelp {
		t.Fatal("← on the menu did not close help")
	}
}

// Opening help over the folder tree, by key or by drawing it, and closing it
// again leaves the tree open: the render used to close it.
func TestHelp_LeavesTheFolderTreeOpen(t *testing.T) {
	m := helpModel(t)
	m.currentF = "INBOX"
	m.treeOpen = true
	m.Update(tea.KeyMsg{Type: tea.KeyF1})
	if !m.showHelp || helpScreens[m.helpSection].name != "Folders" {
		t.Fatalf("F1 over the tree opened section %d", m.helpSection)
	}
	_ = m.View()
	m.Update(tea.KeyMsg{Type: tea.KeyF1})
	if m.showHelp || !m.treeOpen {
		t.Fatalf("after help: help %v tree %v", m.showHelp, m.treeOpen)
	}
}

// TestHelp_RowsNameBoundKeys fails when a help entry names a key that no
// handler in the package answers to. It cannot tell whether the description
// is right (that "g" is group reply, not "first email"), only that the key
// exists; it caught "G", which nothing bound.
func TestHelp_RowsNameBoundKeys(t *testing.T) {
	bound := boundKeys(t)
	for _, e := range helpModel(t).helpEntries() {
		for _, k := range e.keys {
			if !bound[k] {
				t.Errorf("%s/%s: %q names %q, which no handler binds", e.screen, e.desc, e.keyText, k)
			}
		}
	}
}

// boundKeys collects every key the package's handlers compare against: the
// string literals in case clauses and == comparisons, and the tea.Key*
// constants, spelled as KeyMsg.String() spells them, and string constants,
// which is how a key named once (mouseToggleKey) is bound.
func boundKeys(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{" ": true, "space": true}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			collectBoundKey(keys, n)
			return true
		})
	}
	// The list's and the message view's keys are named actions, bound
	// through the keymap table (tui_keymap.go) rather than in case clauses.
	for _, g := range keyTable.Groups {
		for _, b := range g.Bindings {
			for _, k := range b.Keys {
				keys[k] = true
			}
		}
	}
	return keys
}

func collectBoundKey(keys map[string]bool, n ast.Node) {
	switch x := n.(type) {
	case *ast.CaseClause:
		for _, e := range x.List {
			addKeyLiteral(keys, e)
		}
	case *ast.BinaryExpr:
		if x.Op == token.EQL {
			addKeyLiteral(keys, x.X)
			addKeyLiteral(keys, x.Y)
		}
	case *ast.ValueSpec:
		// A key named by a constant, such as mouseToggleKey.
		for _, v := range x.Values {
			addKeyLiteral(keys, v)
		}
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && id.Name == "tea" && strings.HasPrefix(x.Sel.Name, "Key") {
			keys[tea.KeyMsg{Type: teaKeyTypes[x.Sel.Name]}.String()] = true
		}
	}
}

func addKeyLiteral(keys map[string]bool, e ast.Expr) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return
	}
	if s, err := strconv.Unquote(lit.Value); err == nil {
		keys[s] = true
	}
}

// teaKeyTypes are the tea.Key constants the handlers use by name.
var teaKeyTypes = map[string]tea.KeyType{
	"KeyF1": tea.KeyF1, "KeyF2": tea.KeyF2, "KeyF3": tea.KeyF3, "KeyF4": tea.KeyF4,
	"KeyF5": tea.KeyF5, "KeyF6": tea.KeyF6, "KeyF9": tea.KeyF9,
	"KeyEnter": tea.KeyEnter, "KeyEsc": tea.KeyEsc, "KeyTab": tea.KeyTab,
	"KeyUp": tea.KeyUp, "KeyDown": tea.KeyDown, "KeyLeft": tea.KeyLeft, "KeyRight": tea.KeyRight,
	"KeyHome": tea.KeyHome, "KeyEnd": tea.KeyEnd, "KeyPgUp": tea.KeyPgUp, "KeyPgDown": tea.KeyPgDown,
	"KeyCtrlC": tea.KeyCtrlC, "KeySpace": tea.KeySpace, "KeyBackspace": tea.KeyBackspace,
}
