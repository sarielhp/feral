package contactsui

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/unicodetest"
)

// The address column starts at the same cell for a name in any script: the
// name was padded by runes, so a wide (Japanese) name shifted it. The people
// are invented (unicodetest).
func TestLineAndRowText_AlignInAnyScript(t *testing.T) {
	const addr = "x@example.com"
	lineCols := map[int][]string{}
	rowCols := map[int][]string{}
	for _, p := range unicodetest.People {
		sc := contacts.ScoredContact{Contact: contacts.Contact{Name: p.Name, Emails: []string{addr}}}
		line, row := Line(sc), (&Manager{}).rowText(sc)
		li, ri := strings.Index(line, addr), strings.Index(row, addr)
		if li < 0 || ri < 0 {
			t.Fatalf("%s: no address in %q / %q", p.Name, line, row)
		}
		lineCols[terminal.Cells(line[:li])] = append(lineCols[terminal.Cells(line[:li])], p.Name)
		rowCols[terminal.Cells(row[:ri])] = append(rowCols[terminal.Cells(row[:ri])], p.Name)
	}
	if len(lineCols) != 1 || len(rowCols) != 1 {
		t.Fatalf("address starts at cells %v (Line) and %v (rowText); want one column each", lineCols, rowCols)
	}
}
